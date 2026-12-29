// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sentrie-sh/sentrie/api"
)

const (
	pushCmdPort = "[port.f]\nadapter = \"push\"\nauth = { bearer = { env = \"SENTRIE_TEST_PUSH_TOKEN\" } }\n"
	pushCmdBind = "[bind.b]\nport = \"f\"\ndata = [\"com/ex/a\"]\n"
)

func (s *CmdTestSuite) pushRunfile(text string) string {
	path := filepath.Join(s.T().TempDir(), "sentrie.run.toml")
	s.Require().NoError(os.WriteFile(path, []byte(text), 0o600))
	return path
}

func (s *CmdTestSuite) freePort() (string, string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	s.Require().NoError(err)
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	s.Require().NoError(ln.Close())
	return port, net.JoinHostPort("127.0.0.1", port)
}

func (s *CmdTestSuite) pushRequest(method, url, body string) (int, string) {
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	s.Require().NoError(err)
	req.Header.Set("Authorization", "Bearer s3cret")
	resp, err := http.DefaultClient.Do(req)
	s.Require().NoError(err)
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(resp.Body)
	s.Require().NoError(err)
	return resp.StatusCode, string(out)
}

// dataListening waits for the data listener, which starts beside the decision
// listener.
func (s *CmdTestSuite) dataListening(addr string) {
	s.Require().Eventually(func() bool {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	}, 10*time.Second, 10*time.Millisecond)
}

func (s *CmdTestSuite) TestServeTakesPushedData() {
	s.T().Setenv("SENTRIE_TEST_PUSH_TOKEN", "s3cret")
	dir := s.valuePack("data a: number", "data a")
	port, addr := s.freePort()
	sp := s.startServePack(dir, "--run", s.pushRunfile(pushCmdPort+pushCmdBind), "--data-port", port, "--data-listen", "127.0.0.1")
	s.dataListening(addr)

	decide := func() (int, string) {
		return s.pushRequest("POST", "http://"+sp.addr+"/decision/com/ex/pol/v", `{"facts": {}}`)
	}
	code, body := decide()
	s.Equal(http.StatusServiceUnavailable, code, body)
	code, body = s.pushRequest("PUT", "http://"+addr+"/data/b", "7")
	s.Require().Equal(http.StatusOK, code, body)
	code, body = decide()
	s.Require().Equal(http.StatusOK, code, body)
	s.Contains(body, `"value":7`)
	code, _ = s.pushRequest("PUT", "http://"+sp.addr+"/data/b", "8")
	s.Equal(http.StatusNotFound, code, "the decision listener takes no data")
}

func (s *CmdTestSuite) TestServeOpensTheDataListenerOnlyForAPushBind() {
	s.T().Setenv("SENTRIE_TEST_PUSH_TOKEN", "s3cret")
	dir := s.valuePack(`data a: number default "one.json"`, "data a")
	for name, run := range map[string]string{
		"no runfile":         "",
		"push port, no bind": s.pushRunfile(pushCmdPort),
		"only an https bind": s.portsRunfile("https://localhost:1", "", "com/ex/a"),
	} {
		s.Run(name, func() {
			port, addr := s.freePort()
			args := []string{"--data-port", port, "--data-listen", "127.0.0.1"}
			if run != "" {
				args = append(args, "--run", run)
			}
			sp := s.startServePack(dir, args...)
			s.getFromServe(sp, "/health/deep")
			_, err := net.Dial("tcp", addr)
			s.Error(err)
			s.NotContains(sp.logs.String(), "Accepting pushed data")
		})
	}
}

// Everything that stops the data listener stops serve.
func (s *CmdTestSuite) TestServeFailsWhenTheDataListenerCannotStart() {
	dir := s.valuePack("data a: number", "data a")
	run := s.pushRunfile(pushCmdPort + pushCmdBind)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	s.Require().NoError(err)
	defer func() { _ = busy.Close() }()
	busyPort := strconv.Itoa(busy.Addr().(*net.TCPAddr).Port)
	httpPort, _ := s.freePort()
	serve := func(dataPort string) error {
		var err error
		s.captureStdout(func() {
			s.captureStderr(func() {
				err = Execute(s.T().Context(), Setup(s.T().Context(), "test"), []string{"sentrie", "serve", "--pack-location", dir, "--run", run,
					"--http-port", httpPort, "--http-listen", "127.0.0.1", "--data-port", dataPort, "--data-listen", "127.0.0.1"})
			})
		})
		return err
	}

	s.T().Setenv("SENTRIE_TEST_PUSH_TOKEN", "")
	s.ErrorContains(serve(busyPort), "SENTRIE_TEST_PUSH_TOKEN is not set")
	s.T().Setenv("SENTRIE_TEST_PUSH_TOKEN", "s3cret\n")
	s.ErrorContains(serve(busyPort), "that no request can carry")
	s.T().Setenv("SENTRIE_TEST_PUSH_TOKEN", "s3cret")
	s.ErrorContains(serve(busyPort), "invalid or unusable --data-listen/--data-port")
}

func (s *CmdTestSuite) TestServeDrainsBothListeners() {
	s.T().Setenv("SENTRIE_TEST_PUSH_TOKEN", "s3cret")
	port, addr := s.freePort()
	dir := s.valuePack("data a: number", "data a")
	sp := s.startServePack(dir, "--run", s.pushRunfile(pushCmdPort+pushCmdBind), "--data-port", port, "--data-listen", "127.0.0.1")
	s.dataListening(addr)

	// The 100 Continue shows that the handler is waiting for the body.
	open := func(to, requestLine, body string) func() string {
		conn, err := net.Dial("tcp", to)
		s.Require().NoError(err)
		s.T().Cleanup(func() { _ = conn.Close() })
		s.Require().NoError(conn.SetDeadline(time.Now().Add(30 * time.Second)))
		_, err = io.WriteString(conn, requestLine+" HTTP/1.1\r\nHost: h\r\nAuthorization: Bearer s3cret\r\nContent-Type: application/json\r\nConnection: close\r\nContent-Length: "+
			strconv.Itoa(len(body))+"\r\nExpect: 100-continue\r\n\r\n")
		s.Require().NoError(err)
		r := bufio.NewReader(conn)
		line, err := r.ReadString('\n')
		s.Require().NoError(err)
		s.Require().Contains(line, "100")
		_, err = r.ReadString('\n')
		s.Require().NoError(err)
		return func() string {
			_, err := io.WriteString(conn, body)
			s.Require().NoError(err)
			out, err := io.ReadAll(r)
			s.Require().NoError(err)
			return string(out)
		}
	}
	write := open(addr, "PUT /data/b", "7")
	decide := open(sp.addr, "POST /decision/com/ex/pol/v", `{"facts": {}}`)

	s.Require().NoError(sp.cmd.Process.Signal(syscall.SIGTERM))
	s.waitRefusing(sp)
	s.Require().Eventually(func() bool {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			_ = c.Close()
		}
		return err != nil
	}, 10*time.Second, 10*time.Millisecond, "the data listener stops accepting")

	s.Contains(write(), `"version":"1"`)
	s.Contains(decide(), `"value":7`)
	select {
	case <-sp.exited:
		s.NoError(sp.err, sp.logs.String())
	case <-time.After(api.DefaultShutdownGracePeriod):
		s.Fail("serve did not exit")
	}
}

// Nobody can push to a command that evaluates and exits, and it needs no token.
func (s *CmdTestSuite) TestExecAndBenchWithAPushBind() {
	s.T().Setenv("SENTRIE_TEST_PUSH_TOKEN", "")
	run := s.pushRunfile(pushCmdPort + pushCmdBind)

	s.runBoth(s.valuePack(`data a: number default "one.json"`, "data a"), []string{"--run", run}, func(command, stdout, stderr string, err error) {
		s.Require().NoError(err, command)
		s.Contains(stderr, "warning: [bind.b] gets its data by push", command)
		s.Contains(stderr, "warning: data 'com/ex/a' has its default value", command)
		if command == "exec" {
			s.JSONEq(`1`, s.decisionValue(stdout))
		}
	})
	dir := s.valuePack("data a: number", "data a")
	s.runBoth(dir, []string{"--run", run}, func(command, _, _ string, err error) {
		s.ErrorContains(err, "[bind.b] gets its data by push", command)
		s.ErrorContains(err, "use --data-file", command)
		s.ErrorContains(err, "data 'com/ex/a' cannot be read", command)
	})
	s.runBoth(dir, []string{"--run", run, "--data-file", s.writeJSON(`{"com/ex/a": 5}`)}, func(command, stdout, stderr string, err error) {
		s.Require().NoError(err, command)
		s.NotContains(stderr, "push", command)
		if command == "exec" {
			s.JSONEq(`5`, s.decisionValue(stdout))
		}
	})
	var err error
	s.captureStderr(func() {
		err = runValidateCLI(s.T().Context(), []string{"--pack-location", dir, "--run", run})
	})
	s.NoError(err, "validate reads no token")
}

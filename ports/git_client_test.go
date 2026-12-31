// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ports

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/sentrie-sh/sentrie/loader"
	"github.com/sentrie-sh/sentrie/runtime"
)

const flush, delim = "0000", "0001"

func pkt(text string) string { return fmt.Sprintf("%04x%s", len(text)+4, text) }

func gitID(kind string, data []byte, newHash func() hash.Hash) string {
	h := newHash()
	_, _ = fmt.Fprintf(h, "%s %d\x00", kind, len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

func sum(kind, data string) string { return gitID(kind, []byte(data), sha1.New) }

// entry is one object of a crafted pack.
type entry struct {
	kind byte
	size uint64 // announced
	base string // hex, of a delta
	data []byte // compressed
}

func deflate(data []byte) []byte {
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	_, _ = z.Write(data)
	_ = z.Close()
	return b.Bytes()
}

func obj(kind byte, data string) entry {
	return entry{kind: kind, size: uint64(len(data)), data: deflate([]byte(data))}
}

func deltaOf(base, delta string) entry {
	e := obj(7, delta)
	e.base = base
	return e
}

func (e entry) bytes() []byte {
	c := e.kind<<4 | byte(e.size&15)
	var out []byte
	for rest := e.size >> 4; rest > 0; rest >>= 7 {
		out = append(out, c|0x80)
		c = byte(rest & 0x7f)
	}
	out = append(out, c)
	base, _ := hex.DecodeString(e.base)
	return append(append(out, base...), e.data...)
}

func pack(entries ...entry) []byte {
	out := binary.BigEndian.AppendUint32([]byte("PACK\x00\x00\x00\x02"), uint32(len(entries)))
	for _, e := range entries {
		out = append(out, e.bytes()...)
	}
	return out
}

// packfile is the answer to a fetch.
func packfile(data []byte) string {
	out := pkt("packfile\n") + pkt("\x02counting\n") + pkt("\x01")
	for len(data) > 0 {
		n := min(len(data), 1000)
		out += pkt("\x01" + string(data[:n]))
		data = data[n:]
	}
	return out + flush
}

func delta(baseSize, size int, ops ...string) string {
	b := binary.AppendUvarint(nil, uint64(baseSize))
	b = binary.AppendUvarint(b, uint64(size))
	return string(b) + strings.Join(ops, "")
}

func insert(text string) string { return string(rune(len(text))) + text }

const v2 = "version 2\n"

func advertisement(lines ...string) string {
	out := ""
	for _, l := range lines {
		out += pkt(l)
	}
	return out + flush
}

// crafted is a source that answers what it is told to.
type crafted struct {
	adv   string
	refs  string
	fetch map[string]io.Reader // by the wanted id
	sent  []string
}

func (c *crafted) RoundTrip(q *http.Request) (*http.Response, error) {
	answer := func(r io.Reader) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(r)}, nil
	}
	if q.Method == http.MethodGet {
		return answer(strings.NewReader(c.adv))
	}
	body, _ := io.ReadAll(q.Body)
	c.sent = append(c.sent, string(body))
	if strings.Contains(string(body), "command=ls-refs") {
		return answer(strings.NewReader(c.refs))
	}
	_, want, _ := strings.Cut(string(body), "want ")
	want, _, _ = strings.Cut(want, "\n")
	if r, ok := c.fetch[want]; ok {
		delete(c.fetch, want)
		return answer(r)
	}
	return answer(strings.NewReader(pkt("ERR not our ref\n")))
}

func treeOf(mode, name, id string) string {
	raw, _ := hex.DecodeString(id)
	return mode + " " + name + "\x00" + string(raw)
}

// repository is a source with one commit whose tree is the given one, and
// the file x.json.
type repository struct {
	blob, tree, commit string // content
	source             *crafted
}

func newRepository(content, tree string) *repository {
	r := &repository{blob: content, tree: tree}
	if tree == "" {
		r.tree = treeOf("100644", "x.json", sum("blob", content))
	}
	r.commit = "tree " + sum("tree", r.tree) + "\nauthor a\n"
	r.source = &crafted{
		adv:  advertisement(v2, "ls-refs\n", "fetch=shallow filter\n"),
		refs: pkt(sum("commit", r.commit)+" refs/heads/main\n") + flush,
		fetch: map[string]io.Reader{
			sum("commit", r.commit): strings.NewReader(packfile(pack(obj(1, r.commit), obj(2, r.tree)))),
			sum("blob", content):    strings.NewReader(packfile(pack(obj(3, content)))),
		},
	}
	return r
}

// answers replaces the answer to the fetch of the commit.
func (r *repository) answers(answer string) *repository {
	r.source.fetch[sum("commit", r.commit)] = strings.NewReader(answer)
	return r
}

func (s *PortsTestSuite) craftedLoad(source *crafted, path string) (runtime.DataDelivery, error) {
	src := s.gitSource("https://git.invalid/r.git", "main", path, nil, 5*time.Second, nil)
	src.client.http = source
	return s.gitLoad(src)
}

// loadFails also checks that no data comes with the error.
func (s *PortsTestSuite) loadFails(source *crafted, path, want, name string) {
	d, err := s.craftedLoad(source, path)
	s.ErrorContains(err, want, name)
	s.Empty(d.Values, name)
}

func (s *PortsTestSuite) TestGitClientAdvertisement() {
	for name, adv := range map[string]string{
		"with the service line":    pkt("# service=git-upload-pack\n") + flush + advertisement(v2, "fetch=shallow filter\n"),
		"without the service line": advertisement(v2, "agent=x\n", "fetch=shallow filter\n"),
		"no fetch features":        advertisement(v2),
	} {
		r := newRepository("1", "")
		r.source.adv = adv
		_, err := s.craftedLoad(r.source, "x.json")
		s.NoError(err, name)
	}
	const notGit, notV2 = "did not answer like a git repository", "does not speak version 2"
	ref := strings.Repeat("a", 40) + " HEAD\x00multi_ack side-band-64k\n"
	for name, c := range map[string]struct{ adv, want string }{
		"version 0":            {pkt("# service=git-upload-pack\n") + flush + advertisement(ref), notV2},
		"no service line":      {advertisement(ref), notV2},
		"version 1":            {advertisement("version 1\n", ref), notV2},
		"a page":               {"<!DOCTYPE html><html></html>", notGit},
		"nothing":              {"", notGit},
		"only the service":     {pkt("# service=git-upload-pack\n") + flush, notGit},
		"cut off":              {pkt(v2), "ends too early"},
		"refusal at once":      {pkt("ERR Repository not found.\n"), "the source refused: Repository not found."},
		"refusal":              {pkt(v2) + pkt("ERR no such repository\n"), "the source refused: no such repository"},
		"unknown object names": {advertisement(v2, "object-format=sha3\n"), `unknown object format "sha3"`},
	} {
		r := newRepository("1", "")
		r.source.adv = c.adv
		s.loadFails(r.source, "x.json", c.want, name)
	}
}

func (s *PortsTestSuite) TestGitClientOptionsFollowTheSource() {
	for adv, c := range map[string]struct{ shallow, filter bool }{
		"fetch=shallow filter\n": {true, true}, "fetch=shallow\n": {true, false},
		"fetch=filter\n": {false, true}, "fetch\n": {false, false},
	} {
		r := newRepository("1", "")
		r.source.adv = advertisement(v2, adv)
		_, err := s.craftedLoad(r.source, "x.json")
		s.Require().NoError(err, adv)
		s.Require().Len(r.source.sent, 3)
		s.Equal(c.shallow, strings.Contains(r.source.sent[1], "deepen 1"), adv)
		s.Equal(c.filter, strings.Contains(r.source.sent[1], "filter blob:none"), adv)
		s.NotContains(r.source.sent[2], "deepen")
		s.NotContains(r.source.sent[2], "filter")
		s.NotContains(r.source.sent[0], "object-format")
	}
}

func (s *PortsTestSuite) TestGitClientPackets() {
	long := strings.Repeat("e", 400)
	for name, c := range map[string]struct{ answer, want string }{
		"length 3":       {"0003", "malformed packet"},
		"too long":       {"fff1" + strings.Repeat("a", 65517), "malformed packet"},
		"not hex":        {"zzzz", "malformed packet"},
		"cut in length":  {"00", "ends too early"},
		"cut in content": {"0032abc", "ends too early"},
		"no end":         {pkt("x y\n"), "ends too early"},
		"refusal":        {pkt("ERR " + long), "the source refused: " + long[:300] + "... (cut)"},
	} {
		r := newRepository("1", "")
		r.source.refs = c.answer
		s.loadFails(r.source, "x.json", c.want, name)
	}
}

func (s *PortsTestSuite) TestGitClientRefs() {
	good := sum("commit", newRepository("1", "").commit)
	for name, c := range map[string]struct{ refs, want string }{
		"not hex":       {strings.Repeat("z", 40) + " refs/heads/main", "bad id for refs/heads/main"},
		"short":         {good[:38] + " refs/heads/main", "bad id"},
		"of sha256":     {strings.Repeat("a", 64) + " refs/heads/main", "bad id"},
		"bad peeled":    {good + " refs/heads/main peeled:zz", "bad id"},
		"a longer name": {good + " refs/heads/main2", "the repository has no refs/heads/main or"},
		"one field":     {good, "the repository has no"},
		"unborn":        {"unborn HEAD symref-target:refs/heads/main", "the repository has no"},
		"both, peeled":  {good + " refs/heads/main\n" + good + " refs/tags/main", "has both refs/heads/main and refs/tags/main"},
	} {
		r := newRepository("1", "")
		r.source.refs = ""
		for _, line := range strings.Split(c.refs, "\n") {
			r.source.refs += pkt(line + "\n")
		}
		r.source.refs += flush
		s.loadFails(r.source, "x.json", c.want, name)
	}

	// The names of a repository with SHA-256 are longer, and the source is told.
	r := newRepository("1", "")
	r.source.adv = advertisement(v2, "object-format=sha256\n")
	id := strings.Repeat("a", 64)
	r.source.refs = pkt(id+" refs/heads/main\n") + flush
	s.loadFails(r.source, "x.json", "the source refused", "sha256")
	s.Require().Len(r.source.sent, 2)
	for _, sent := range r.source.sent {
		s.Contains(sent, "object-format=sha256\n")
	}
}

func (s *PortsTestSuite) TestGitClientSideband() {
	r := newRepository("1", "")
	good := pack(obj(1, r.commit), obj(2, r.tree))
	for name, c := range map[string]struct{ answer, want string }{
		"error":            {pkt("packfile\n") + pkt("\x03out of memory\n"), "the source failed: out of memory"},
		"unknown band":     {pkt("packfile\n") + pkt("\x04x"), "malformed packet"},
		"ends in the pack": {pkt("packfile\n") + pkt("\x01"+string(good[:20])) + flush, "ends too early"},
		"no pack":          {flush, "ends too early"},
		"refusal":          {pkt("ERR denied\n"), "the source refused: denied"},
		"only progress":    {pkt("packfile\n") + strings.Repeat(pkt("\x02working\n"), 3), "ends too early"},
	} {
		s.loadFails(newRepository("1", "").answers(c.answer).source, "x.json", c.want, name)
	}
	// A flush ends the answer, whatever follows it.
	s.loadFails(newRepository("1", "").answers(pkt("packfile\n")+pkt("\x01"+string(good[:20]))+flush+
		pkt("\x01"+string(good[20:]))).source, "x.json", "ends too early", "a flush in the pack")

	// Empty packets are passed over.
	_, err0 := s.craftedLoad(newRepository("1", "").answers(pkt("packfile\n")+pkt("")+pkt("\x01"+string(good))).source, "x.json")
	s.NoError(err0)

	// Sections before the pack are passed over.
	_, err := s.craftedLoad(r.answers(pkt("shallow-info\n")+pkt("shallow x\n")+delim+packfile(good)).source, "x.json")
	s.NoError(err)
}

func (s *PortsTestSuite) TestGitClientObjects() {
	blob := sum("blob", "1")
	answer := func(entries ...entry) string { return packfile(pack(entries...)) }
	r := newRepository("1", "")
	commit := sum("commit", r.commit)

	s.loadFails(newRepository("1", "").answers(answer(obj(2, r.tree))).source, "x.json",
		"did not send commit "+commit, "no commit")
	s.loadFails(newRepository("1", "").answers(answer(obj(3, r.commit), obj(2, r.tree))).source, "x.json",
		"did not send commit", "the commit as a blob has another id")
	s.loadFails(newRepository("1", "").answers(answer(obj(1, r.commit))).source, "x.json",
		"did not send tree "+sum("tree", r.tree), "no tree")
	s.loadFails(newRepository("1", "").answers(answer(obj(1, r.commit), obj(2, r.tree+" "))).source, "x.json",
		"did not send tree", "another tree")

	other := newRepository("1", "")
	other.source.fetch[blob] = strings.NewReader(answer(obj(3, "2")))
	s.loadFails(other.source, "x.json", "did not send blob "+blob, "another blob than the one asked for")

	// A change of one byte, also in a file that comes with the commit.
	changed := newRepository("12345", "")
	changed.source.fetch[sum("blob", "12345")] = strings.NewReader(answer(obj(3, "12346")))
	s.loadFails(changed.source, "x.json", "did not send blob", "a changed byte")
	s.loadFails(newRepository("12345", "").answers(answer(obj(1, r.commit), obj(2, r.tree), obj(3, "2"))).source, "x.json",
		"did not send commit", "a changed byte, together with the commit")

	bad := newRepository("1", "")
	bad.commit = "parent x\n"
	bad.source.refs = pkt(sum("commit", bad.commit)+" refs/heads/main\n") + flush
	bad.source.fetch[sum("commit", bad.commit)] = strings.NewReader(answer(obj(1, bad.commit)))
	s.loadFails(bad.source, "x.json", "is malformed", "a commit without a tree")

	// The "tree" of this commit is a blob.
	bad.commit = "tree " + blob + "\n"
	bad.source.refs = pkt(sum("commit", bad.commit)+" refs/heads/main\n") + flush
	bad.source.fetch[sum("commit", bad.commit)] = strings.NewReader(answer(obj(1, bad.commit), obj(3, "1")))
	s.loadFails(bad.source, "x.json", "object "+blob+" is a blob, not a tree", "a blob for a tree")

	// The "file" is a tree.
	empty := newRepository("1", treeOf("100644", "x.json", sum("tree", "")))
	empty.answers(answer(obj(1, empty.commit), obj(2, empty.tree), obj(2, "")))
	s.loadFails(empty.source, "x.json", "is a tree, not a blob", "a tree for a file")

	for name, c := range map[string]struct{ tree, path, want string }{
		"no NUL":          {"100644 x.json", "x.json", "malformed directory"},
		"no space":        {"100644\x00" + strings.Repeat("a", 20), "x.json", "malformed directory"},
		"short id":        {"100644 x.json\x00abc", "x.json", "malformed directory"},
		"no mode":         {treeOf("", "x.json", blob), "x.json", "has no file"},
		"a symbolic link": {treeOf("120000", "x.json", blob), "x.json", "is not a regular file"},
		"a submodule":     {treeOf("160000", "x.json", blob), "x.json", "is not a regular file"},
		"below a link":    {treeOf("120000", "d", blob), "d/x.json", "has no file"},
	} {
		s.loadFails(newRepository("1", c.tree).source, c.path, c.want, name)
	}
}

// The size limit holds from what the source announces, before the content.
func (s *PortsTestSuite) TestGitClientTooLargeAFile() {
	r := newRepository("1", "")
	huge := entry{kind: 3, size: uint64(loader.MaxDataFileSize) + 1}
	// The source says no more than the size.
	r.source.fetch[sum("blob", "1")] = io.MultiReader(
		strings.NewReader(pkt("packfile\n")+pkt("\x01"+string(pack(huge)))),
		readerFunc(func([]byte) (int, error) { return 0, errors.New("read on") }))
	s.loadFails(r.source, "x.json", "the dataset is larger than the 16777216 byte limit", "announced")
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(b []byte) (int, error) { return f(b) }

// read reads a pack with a budget.
func read(data []byte, limit int64) (gitObjects, error) {
	return readPack(bufio.NewReader(bytes.NewReader(data)), limit, sha1.New)
}

func allocated() uint64 {
	var m goruntime.MemStats
	goruntime.ReadMemStats(&m)
	return m.TotalAlloc
}

func (s *PortsTestSuite) TestGitPack() {
	good := pack(obj(3, "hello"), obj(4, "tag"))
	objects, err := read(good, 1<<20)
	s.Require().NoError(err)
	s.Equal(gitObject{"blob", []byte("hello")}, objects[sum("blob", "hello")])
	s.Equal("tag", objects[sum("tag", "tag")].kind)
	for n := range len(good) {
		_, err := read(good[:n], 1<<20)
		s.Error(err, "cut after %d bytes", n)
	}
	change := func(i int, b byte) []byte {
		out := bytes.Clone(good)
		out[i] = b
		return out
	}
	sized := func(e entry, size uint64) entry {
		e.size = size
		return e
	}
	badSum := obj(3, "hello")
	badSum.data[len(badSum.data)-1] ^= 1
	for name, c := range map[string]struct {
		pack []byte
		want string
	}{
		"magic":            {change(0, 'J'), "not send a pack of version 2"},
		"version":          {change(7, 3), "not send a pack of version 2"},
		"count too large":  {change(11, 3), "EOF"},
		"type 0":           {pack(obj(0, "x")), "unknown type 0"},
		"type 5":           {pack(obj(5, "x")), "unknown type 5"},
		"type 6":           {pack(obj(6, "x")), "unknown type 6"},
		"longer than said": {pack(sized(obj(3, "hello"), 4)), "longer than it said"},
		"shorter":          {pack(sized(obj(3, "hello"), 6)), "reading an object"},
		"bad checksum":     {pack(badSum), "invalid checksum"},
		"not compressed":   {pack(entry{kind: 3, size: 1, data: []byte("zzz")}), "invalid header"},
		"endless size":     {append(pack(entry{})[:12], bytes.Repeat([]byte{0xff}, 20)...), "more than the limit"},
		"huge":             {pack(entry{kind: 3, size: 1 << 50}), "more than the limit"},
		"missing base":     {pack(deltaOf(sum("blob", "nowhere"), delta(1, 1, insert("a")))), "missing object"},
	} {
		before := allocated()
		objects, err := read(c.pack, 1<<20)
		s.ErrorContains(err, c.want, name)
		s.Nil(objects, name)
		s.Less(allocated()-before, uint64(16<<20), name)
	}

	// Each object costs, however small.
	flood := make([]entry, 100)
	for i := range flood {
		flood[i] = obj(3, "")
	}
	_, err = read(pack(flood...), 100*gitObjectCost)
	s.NoError(err)
	_, err = read(pack(flood...), 100*gitObjectCost-1)
	s.ErrorIs(err, errGitTooLarge)
	_, err = read(pack(obj(3, "abc")), gitObjectCost+3)
	s.NoError(err)
	_, err = read(pack(obj(3, "abc")), gitObjectCost+2)
	s.ErrorIs(err, errGitTooLarge)
}

func (s *PortsTestSuite) TestGitDeltas() {
	base := "0123456789"
	id := sum("blob", base)
	// copy 4 bytes from offset 2, then insert.
	first := delta(10, 6, "\x91\x02\x04", insert("ab"))
	firstResult := "2345ab"
	// on the result of the first: all of it, and one more.
	second := delta(6, 7, "\x90\x06", insert("!"))
	d1, d2 := deltaOf(id, first), deltaOf(sum("blob", firstResult), second)
	other := deltaOf(id, delta(10, 1, insert("z")))
	for name, entries := range map[string][]entry{
		"after the base":  {obj(3, base), d1, d2, other},
		"before the base": {d1, other, obj(3, base), d2},
		"the chain first": {d2, d1, other, obj(3, base)},
		"the base twice":  {d2, obj(3, base), d1, obj(3, base), other},
	} {
		objects, err := read(pack(entries...), 1<<20)
		s.Require().NoError(err, name)
		s.Len(objects, 4, name)
		for _, want := range []string{firstResult, "2345ab!", "z"} {
			s.Equal(gitObject{"blob", []byte(want)}, objects[sum("blob", want)], name)
		}
	}
	// The result is of the kind of its base.
	objects, err := read(pack(obj(2, base), deltaOf(sum("tree", base), first)), 1<<20)
	s.Require().NoError(err)
	s.Equal("tree", objects[sum("tree", firstResult)].kind)

	// A copy of length 0 is one of 65536, and each byte of offset and length
	// counts.
	big := make([]byte, 1<<17+10)
	for i := range big {
		big[i] = byte(i*7 + i>>8)
	}
	for name, c := range map[string]struct {
		op   string
		want []byte
	}{
		"length 0":      {"\x80", big[:0x10000]},
		"offset byte 2": {"\x92\x01\x04", big[0x100:0x104]},
		"offset byte 3": {"\x94\x01\x04", big[0x10000:0x10004]},
		"length byte 2": {"\xa0\x01", big[:0x100]},
		"length byte 3": {"\xc0\x01", big[:0x10000]},
		"both and more": {"\xf1\x01\x01\x00\x01", big[1 : 1+0x10001]},
	} {
		got, err := (&packReader{budget: 1 << 20}).change(gitObject{"blob", big}, []byte(delta(len(big), len(c.want), c.op)))
		s.Require().NoError(err, name)
		s.True(bytes.Equal(c.want, got.data), name)
	}

	for name, d := range map[string]string{
		"nothing":             "",
		"no result size":      "\x0a",
		"endless size":        strings.Repeat("\xff", 11),
		"endless result":      "\x0a" + strings.Repeat("\xff", 11),
		"wrong base size":     delta(9, 1, insert("a")),
		"instruction 0":       delta(10, 1, "\x00"),
		"insert past the end": delta(10, 5, "\x05ab"),
		"copy cut off":        delta(10, 4, "\x91\x02"),
		"copy past the base":  delta(10, 4, "\x91\x08\x04"),
		"copy far away":       delta(10, 1, "\x98\xff\x01"),
		"longer than said":    delta(10, 1, insert("ab")),
		"copy longer":         delta(10, 1, "\x90\x04"),
		"shorter than said":   delta(10, 3, insert("ab")),
		"instruction 0 first": delta(10, 1, "\x00", insert("a")),
	} {
		_, err := read(pack(obj(3, base), deltaOf(id, d)), 1<<20)
		s.ErrorIs(err, errGitDelta, name)
		// The same when it waits for its base.
		_, err = read(pack(deltaOf(id, d), obj(3, base)), 1<<20)
		s.ErrorIs(err, errGitDelta, name)
	}
	before := allocated()
	_, err = read(pack(obj(3, base), deltaOf(id, delta(10, 1<<40))), 1<<20)
	s.ErrorIs(err, errGitTooLarge)
	s.Less(allocated()-before, uint64(16<<20))
	// A length that is cut off is not one of 0, which would be 65536.
	_, err = (&packReader{budget: 1 << 20}).change(gitObject{"blob", big}, []byte(delta(len(big), 1<<16, "\x90")))
	s.ErrorIs(err, errGitDelta)
	// A delta stops at the size that it announced.
	before = allocated()
	_, err = (&packReader{budget: 1 << 20}).change(gitObject{"blob", big},
		[]byte(delta(len(big), 1, strings.Repeat("\x80", 1000))))
	s.ErrorIs(err, errGitDelta)
	s.Less(allocated()-before, uint64(16<<20))

	// The result counts against the budget, as the delta itself does.
	used := int64(3*gitObjectCost + len(base) + len(first) + len(firstResult))
	_, err = read(pack(obj(3, base), d1), used)
	s.NoError(err)
	_, err = read(pack(obj(3, base), d1), used-1)
	s.ErrorIs(err, errGitTooLarge)
}

func FuzzReadPack(f *testing.F) {
	id := sum("blob", "0123456789")
	f.Add(pack(obj(3, "0123456789"), deltaOf(id, delta(10, 6, "\x91\x02\x04", insert("ab")))))
	f.Add(pack(deltaOf(id, delta(10, 1, insert("z"))), obj(3, "0123456789")))
	f.Add(pack(obj(1, "tree x\n"), obj(2, "")))
	f.Fuzz(func(t *testing.T, data []byte) {
		const limit = 1 << 20
		for _, newHash := range []func() hash.Hash{sha1.New, sha256.New} {
			objects, err := readPack(bufio.NewReader(bytes.NewReader(data)), limit, newHash)
			total := 0
			for key, o := range objects {
				total += len(o.data)
				if err != nil || key != gitID(o.kind, o.data, newHash) {
					t.Fatal("an object under another id than its own")
				}
			}
			if total > limit {
				t.Fatalf("%d bytes of objects", total)
			}
		}
	})
}

func FuzzChange(f *testing.F) {
	f.Add([]byte("0123456789"), []byte(delta(10, 6, "\x91\x02\x04", insert("ab"))))
	f.Add([]byte("0123456789"), []byte(delta(10, 1<<30, "\x80")))
	f.Add([]byte{}, []byte(delta(0, 0)))
	f.Fuzz(func(t *testing.T, base, d []byte) {
		const limit = 1 << 20
		p := &packReader{budget: limit}
		got, err := p.change(gitObject{"blob", base}, d)
		if err == nil && (len(got.data) > limit || p.budget != limit-gitObjectCost-int64(len(got.data))) {
			t.Fatalf("%d bytes, %d left", len(got.data), p.budget)
		}
	})
}

func FuzzConnectRefs(f *testing.F) {
	id := strings.Repeat("a", 40)
	f.Add(advertisement(v2, "fetch=shallow filter\n"), pkt(id+" refs/heads/main peeled:"+id+"\n")+flush)
	f.Add(pkt("# service=git-upload-pack\n")+flush+advertisement(v2, "object-format=sha256\n"), flush)
	f.Add(advertisement(id+" HEAD\n"), pkt("ERR no\n"))
	f.Fuzz(func(t *testing.T, adv, refs string) {
		client := &gitClient{url: "https://git.invalid", http: &crafted{adv: adv, refs: refs}}
		remote, err := client.connect(context.Background())
		if err != nil {
			return
		}
		found, err := remote.refs(context.Background(), []string{"refs/heads/main"})
		for _, ref := range found {
			if err == nil && (ref.name != "refs/heads/main" || len(ref.id) != 2*remote.newHash().Size()) {
				t.Fatalf("found %q %q", ref.name, ref.id)
			}
		}
	})
}

// peakHeap returns how far the heap grew while fn ran.
func peakHeap(fn func()) uint64 {
	goruntime.GC()
	var m goruntime.MemStats
	goruntime.ReadMemStats(&m)
	base, peak := m.HeapAlloc, m.HeapAlloc
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			var m goruntime.MemStats
			goruntime.ReadMemStats(&m)
			peak = max(peak, m.HeapAlloc)
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	fn()
	close(done)
	<-stopped
	return peak - base
}

// flood is a pack of as many different objects as n says, made by entry.
func flood(n int, entry func(data []byte) entry) []byte {
	var packed, one bytes.Buffer
	z := zlib.NewWriter(&one)
	packed.WriteString("PACK\x00\x00\x00\x02")
	packed.Write(binary.BigEndian.AppendUint32(nil, uint32(n)))
	for i := range n {
		e := entry(binary.AppendUvarint(nil, uint64(i)))
		one.Reset()
		z.Reset(&one)
		_, _ = z.Write(e.data)
		_ = z.Close()
		e.size, e.data = uint64(len(e.data)), one.Bytes()
		packed.Write(e.bytes())
	}
	return packed.Bytes()
}

// Small objects reach the limit of a fetch long before they fill the memory.
func (s *PortsTestSuite) TestGitPackFloods() {
	// More than the limit holds, and far fewer than it would at a low cost.
	const n = maxGitFetch/gitObjectCost + 1
	s.Require().Less(n, 200_000)
	for name, data := range map[string][]byte{
		"blobs": flood(n, func(data []byte) entry { return entry{kind: 3, data: data} }),
		"deltas that wait": flood(n, func(data []byte) entry {
			return entry{kind: 7, base: sum("blob", "nowhere"), data: data}
		}),
	} {
		var err error
		grew := peakHeap(func() { _, err = read(data, maxGitFetch) })
		s.ErrorIs(err, errGitTooLarge, name)
		s.Less(grew, uint64(150<<20), name)
	}

	// One decompressor serves all objects, each would take about 40 KB.
	data := flood(2000, func(data []byte) entry { return entry{kind: 3, data: data} })
	before := allocated()
	_, err := read(data, maxGitFetch)
	s.NoError(err)
	s.Less(allocated()-before, uint64(30<<20))
}

func (s *PortsTestSuite) TestGitClientTextOfTheSource() {
	const nasty = "no\x1b[2J\r\nlevel=INFO\u202e done\x00\u2028x"
	const clean = "no [2J  level=INFO  done  x"
	for name, c := range map[string]struct {
		answer func(*repository)
		want   string
	}{
		"ERR": {func(r *repository) { r.source.refs = pkt("ERR " + nasty) }, "the source refused: " + clean},
		"sideband": {func(r *repository) { r.answers(pkt("packfile\n") + pkt("\x03"+nasty)) },
			"the source failed: " + clean},
		"object format": {func(r *repository) { r.source.adv = advertisement(v2, "object-format=a\x1bb\u202ec\n") },
			`the repository uses the unknown object format "a b c"`},
	} {
		r := newRepository("1", "")
		c.answer(r)
		_, err := s.craftedLoad(r.source, "x.json")
		s.EqualError(err, c.want, name)
	}
}

func (s *PortsTestSuite) TestGitClientARefSentTwice() {
	r := newRepository("1", "")
	line := pkt(sum("commit", r.commit) + " refs/heads/main\n")
	r.source.refs = line + line + flush
	s.loadFails(r.source, "x.json", "the source sent refs/heads/main twice", "twice")
}

func (s *PortsTestSuite) TestGitClientTooLargeACommit() {
	answer := packfile(pack(entry{kind: 2, size: 1 << 30}))
	for features, want := range map[string]func(commit string) string{
		"fetch=shallow filter\n": func(commit string) string {
			return "the directories of commit " + commit + " are larger than the 67108864 byte limit"
		},
		"fetch=shallow\n": func(commit string) string {
			return "commit " + commit + " is larger than the 67108864 byte limit, and the source cannot send one file alone"
		},
	} {
		r := newRepository("1", "").answers(answer)
		r.source.adv = advertisement(v2, features)
		_, err := s.craftedLoad(r.source, "x.json")
		s.EqualError(err, want(sum("commit", r.commit)), features)
	}
}

// Some old tools wrote the mode of a directory with a zero in front.
func (s *PortsTestSuite) TestGitClientOldDirectoryMode() {
	inner := treeOf("100644", "x.json", sum("blob", "7"))
	r := newRepository("7", treeOf("040000", "d", sum("tree", inner)))
	r.answers(packfile(pack(obj(1, r.commit), obj(2, r.tree), obj(2, inner))))
	d, err := s.craftedLoad(r.source, "d/x.json")
	s.Require().NoError(err)
	s.EqualValues(7, d.Values["a/x"].Any())
}

// What a commit says its tree is must be an id before it gets into an error.
func (s *PortsTestSuite) TestGitClientACommitWithABadTreeID() {
	for name, id := range map[string]string{
		"a control character": strings.Repeat("a", 39) + "\x1b",
		"a long line":         strings.Repeat("z", 1<<20),
		"a long id":           strings.Repeat("ab", 1<<19),
		"too short":           strings.Repeat("a", 38),
		"of sha256":           strings.Repeat("a", 64),
		"nothing":             "",
	} {
		r := newRepository("1", "")
		r.commit = "tree " + id + "\n"
		commit := sum("commit", r.commit)
		r.source.refs = pkt(commit+" refs/heads/main\n") + flush
		r.source.fetch[commit] = strings.NewReader(packfile(pack(obj(1, r.commit))))
		_, err := s.craftedLoad(r.source, "x.json")
		s.EqualError(err, "commit "+commit+" is malformed", name)
	}
}

// endless repeats text for ever.
func endless(text string) io.Reader {
	var left string
	return readerFunc(func(b []byte) (int, error) {
		if left == "" {
			left = text
		}
		n := copy(b, left)
		left = left[n:]
		return n, nil
	})
}

func (s *PortsTestSuite) TestGitClientAnAnswerWithoutEnd() {
	r := newRepository("1", "")
	r.source.fetch[sum("blob", "1")] = io.MultiReader(
		strings.NewReader(pkt("packfile\n")), endless(pkt("\x02"+strings.Repeat("a", 60000))))
	s.loadFails(r.source, "x.json", "the dataset is larger than", "progress")
}

// A file that came with the commit is held to the limit too.
func (s *PortsTestSuite) TestGitClientFileLimit() {
	for name, together := range map[string]bool{"with the commit": true, "by itself": false} {
		r := newRepository("12345", "")
		if together {
			r.answers(packfile(pack(obj(1, r.commit), obj(2, r.tree), obj(3, r.blob))))
		}
		client := &gitClient{url: "https://git.invalid", http: r.source}
		remote, err := client.connect(s.T().Context())
		s.Require().NoError(err)
		data, err := remote.file(s.T().Context(), sum("commit", r.commit), "x.json", 4)
		s.EqualError(err, "the dataset is larger than the 4 byte limit", name)
		s.Nil(data, name)
	}
}

type tripper func(*http.Request) (*http.Response, error)

func (f tripper) RoundTrip(q *http.Request) (*http.Response, error) { return f(q) }

func (s *PortsTestSuite) TestGitClientURLWithASlash() {
	src := s.gitSource("https://git.invalid/r.git/", "main", "x.json", nil, time.Second, nil)
	var asked []string
	src.client.http = tripper(func(q *http.Request) (*http.Response, error) {
		asked = append(asked, q.URL.String())
		return nil, errors.New("down")
	})
	_, err := s.gitLoad(src)
	s.Require().ErrorContains(err, "down")
	s.Equal([]string{"https://git.invalid/r.git/info/refs?service=git-upload-pack"}, asked)
}

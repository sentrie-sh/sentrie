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
	"slices"
	"strconv"
	"strings"

	"github.com/sentrie-sh/sentrie/xerr"
)

// This file is a git client that can do one thing: read files of a commit over
// HTTP. It speaks version 2 of the protocol (gitprotocol-v2 and gitformat-pack in
// git's documentation) and keeps objects in memory only.
//
// Nothing that a source sends is taken on trust. An object is stored under the
// hash of its content, so whatever is reached from a commit id belongs to that
// commit, and everything that grows has a limit. In most repositories the hash is
// SHA-1. Unlike git, this does not look for signs of a forged collision, which
// only someone who can already write to the repository could use.

// maxGitFetch limits what one fetch may take in memory.
const maxGitFetch = 64 << 20

// gitObjectCost is what an object counts for besides its content. It is more than
// the memory that a small one takes, so that a flood of them reaches the limit.
const gitObjectCost = 512

// maxGitText is how much of a text of the source an error may hold.
const maxGitText = 300

var (
	errGitPacket   = errors.New("the source sent a malformed packet")
	errGitTooLarge = errors.New("the source sent more than the limit")
	errGitShort    = errors.New("the answer of the source ends too early")
	errGitDelta    = errors.New("the source sent a malformed delta")
)

// gitClient talks to one repository.
type gitClient struct {
	url    string // without a "/" at the end
	header string // of Authorization; "" sends none
	http   http.RoundTripper
}

// gitRemote is what the source said it can do.
type gitRemote struct {
	*gitClient
	format  string // of object ids: "sha1" or "sha256", or "" for sha1 if it did not say
	shallow bool   // it can leave out the history
	filter  bool   // it can leave out the content of files
}

// gitRef is a branch or tag, and the object it points to. For an annotated tag
// that is what the tag stands for.
type gitRef struct{ name, id string }

type gitObject struct {
	kind string // "commit", "tree", "blob" or "tag"
	data []byte
}

// gitObjects holds objects by id.
type gitObjects map[string]gitObject

// connect asks the source what it can do.
func (c *gitClient) connect(ctx context.Context) (*gitRemote, error) {
	body, err := c.do(ctx, http.MethodGet, "/info/refs?service=git-upload-pack", nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	r := &gitRemote{gitClient: c}
	in := newPktReader(body, maxGitFetch)
	version2 := false
	for {
		line, end, err := in.next()
		switch {
		case !version2 && (errors.Is(err, errGitPacket) || errors.Is(err, errGitShort)):
			return nil, errors.New("the source did not answer like a git repository")
		case err != nil:
			return nil, err
		case end && version2:
			return r, nil
		case end: // of the "# service" line, which some sources send first
			continue
		}
		name, value, _ := strings.Cut(strings.TrimSuffix(string(line), "\n"), "=")
		switch {
		case name == "version 2":
			version2 = true
		case strings.HasPrefix(name, "# service"):
		case !version2:
			return nil, errors.New("the source does not speak version 2 of the git protocol")
		case name == "fetch":
			r.shallow = slices.Contains(strings.Fields(value), "shallow")
			r.filter = slices.Contains(strings.Fields(value), "filter")
		case name == "object-format":
			if value != "sha1" && value != "sha256" {
				return nil, fmt.Errorf("the repository uses the unknown object format %q", xerr.Excerpt(value, maxGitText))
			}
			r.format = value
		}
	}
}

// refs returns those of the named refs that exist.
func (r *gitRemote) refs(ctx context.Context, names []string) ([]gitRef, error) {
	args := []string{"peel"}
	for _, name := range names {
		args = append(args, "ref-prefix "+name)
	}
	body, err := r.command(ctx, "ls-refs", args)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	var found []gitRef
	in := newPktReader(body, maxGitFetch)
	for {
		line, end, err := in.next()
		if err != nil {
			return nil, err
		}
		if end {
			return found, nil
		}
		// "<id> <name>", and then attributes such as "peeled:<id>".
		fields := strings.Fields(string(line))
		if len(fields) < 2 || !slices.Contains(names, fields[1]) { // a longer name with the same prefix
			continue
		}
		if slices.ContainsFunc(found, func(ref gitRef) bool { return ref.name == fields[1] }) {
			return nil, fmt.Errorf("the source sent %s twice", fields[1])
		}
		ref := gitRef{name: fields[1], id: fields[0]}
		for _, attr := range fields[2:] {
			if id, ok := strings.CutPrefix(attr, "peeled:"); ok {
				ref.id = id
			}
		}
		if !r.isID(ref.id) {
			return nil, fmt.Errorf("the source sent a bad id for %s", ref.name)
		}
		found = append(found, ref)
	}
}

// file returns the content of the file at path in a commit.
func (r *gitRemote) file(ctx context.Context, commit, path string, limit int64) ([]byte, error) {
	objects, err := r.fetch(ctx, commit, maxGitFetch, "deepen 1", "filter blob:none")
	switch {
	case errors.Is(err, errGitTooLarge) && !r.filter:
		return nil, fmt.Errorf("commit %s is larger than the %d byte limit, and the source cannot send one file alone", commit, maxGitFetch)
	case errors.Is(err, errGitTooLarge):
		return nil, fmt.Errorf("the directories of commit %s are larger than the %d byte limit", commit, maxGitFetch)
	case err != nil:
		return nil, err
	}
	data, err := objects.get(commit, "commit")
	if err != nil {
		return nil, err
	}
	line, _, _ := strings.Cut(string(data), "\n")
	id, ok := strings.CutPrefix(line, "tree ")
	if !ok || !r.isID(id) {
		return nil, fmt.Errorf("commit %s is malformed", commit)
	}
	mode := "40000"
	for name := range strings.SplitSeq(path, "/") {
		if mode != "40000" {
			return nil, fmt.Errorf("commit %s has no file %q", commit, path)
		}
		tree, err := objects.get(id, "tree")
		if err != nil {
			return nil, err
		}
		if mode, id, err = treeEntry(tree, name, r.newHash().Size()); err != nil {
			return nil, err
		}
		if mode == "" {
			return nil, fmt.Errorf("commit %s has no file %q", commit, path)
		}
	}
	if !strings.HasPrefix(mode, "100") { // a directory, a symbolic link or a submodule
		return nil, fmt.Errorf("%q in commit %s is not a regular file", path, commit)
	}
	tooLarge := fmt.Errorf("the dataset is larger than the %d byte limit", limit)
	if _, ok := objects[id]; !ok { // it is there if the source cannot filter
		objects, err = r.fetch(ctx, id, limit+gitObjectCost)
		if errors.Is(err, errGitTooLarge) {
			return nil, tooLarge
		}
		if err != nil {
			return nil, err
		}
	}
	data, err = objects.get(id, "blob")
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, tooLarge
	}
	return data, nil
}

// treeEntry finds a name in a tree object, which is a list of
// "<mode> <name>\0<id>". The mode is "" if there is none.
func treeEntry(tree []byte, name string, idSize int) (mode, id string, err error) {
	for len(tree) > 0 {
		head, rest, ok := bytes.Cut(tree, []byte{0})
		entryMode, entryName, ok2 := strings.Cut(string(head), " ")
		if !ok || !ok2 || len(rest) < idSize {
			return "", "", errors.New("the source sent a malformed directory")
		}
		if entryName == name {
			// Some old tools wrote "040000" for a directory.
			return strings.TrimLeft(entryMode, "0"), hex.EncodeToString(rest[:idSize]), nil
		}
		tree = rest[idSize:]
	}
	return "", "", nil
}

func (o gitObjects) get(id, kind string) ([]byte, error) {
	object, ok := o[id]
	if !ok {
		return nil, fmt.Errorf("the source did not send %s %s", kind, id)
	}
	if object.kind != kind {
		return nil, fmt.Errorf("object %s is a %s, not a %s", id, object.kind, kind)
	}
	return object.data, nil
}

// fetch downloads the object with the given id and what it refers to. The options
// that the source does not know are left out.
func (r *gitRemote) fetch(ctx context.Context, id string, limit int64, options ...string) (gitObjects, error) {
	args := []string{"no-progress", "want " + id}
	for _, option := range options {
		if strings.HasPrefix(option, "deepen ") && r.shallow || strings.HasPrefix(option, "filter ") && r.filter {
			args = append(args, option)
		}
	}
	body, err := r.command(ctx, "fetch", append(args, "done"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	in := newPktReader(body, 2*limit+maxPkt) // packed, content is hardly ever larger than it is
	for {
		line, _, err := in.next()
		if err != nil {
			return nil, err
		}
		if string(line) == "packfile\n" { // the last section of the answer
			return readPack(bufio.NewReader(&sideband{in: in}), limit, r.newHash)
		}
	}
}

// isID says whether text is an object id. Others must not get into an error.
func (r *gitRemote) isID(text string) bool {
	id, err := hex.DecodeString(text)
	return err == nil && len(id) == r.newHash().Size()
}

func (r *gitRemote) newHash() hash.Hash {
	if r.format == "sha256" {
		return sha256.New()
	}
	return sha1.New()
}

// command sends one command of version 2 and returns the answer.
func (r *gitRemote) command(ctx context.Context, name string, args []string) (io.ReadCloser, error) {
	var b bytes.Buffer
	line := func(text string) { fmt.Fprintf(&b, "%04x%s\n", len(text)+5, text) }
	line("command=" + name)
	if r.format != "" {
		line("object-format=" + r.format)
	}
	b.WriteString("0001") // the arguments follow
	for _, arg := range args {
		line(arg)
	}
	b.WriteString("0000")
	return r.do(ctx, http.MethodPost, "/git-upload-pack", &b)
}

// do sends a request and returns the body of a good answer.
func (c *gitClient) do(ctx context.Context, method, path string, body io.Reader) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Git-Protocol", "version=2")
	req.Header.Set("Cache-Control", "no-cache")
	if body != nil {
		req.Header.Set("Content-Type", "application/x-git-upload-pack-request")
		req.Header.Set("Accept", "application/x-git-upload-pack-result")
	}
	if c.header != "" {
		req.Header.Set("Authorization", c.header)
	}
	resp, err := c.http.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if err := checkStatus(resp.StatusCode); err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	return resp.Body, nil
}

// maxPkt is the longest packet of the protocol.
const maxPkt = 65520

// pktReader reads packets: four hex digits with the length, themselves included,
// and then the content.
type pktReader struct {
	r   io.LimitedReader
	buf [maxPkt]byte
}

func newPktReader(r io.Reader, limit int64) *pktReader {
	return &pktReader{r: io.LimitedReader{R: r, N: limit}}
}

// next returns the next packet, which is valid until the next call. The lengths 0
// to 2 stand for the end of a section or of the answer.
func (p *pktReader) next() (line []byte, end bool, err error) {
	if err := p.fill(p.buf[:4]); err != nil {
		return nil, false, err
	}
	n, err := strconv.ParseUint(string(p.buf[:4]), 16, 16)
	switch {
	case err != nil || n == 3 || n > maxPkt:
		return nil, false, errGitPacket
	case n < 3:
		return nil, true, nil
	}
	line = p.buf[:n-4]
	if err := p.fill(line); err != nil {
		return nil, false, err
	}
	if text, ok := bytes.CutPrefix(line, []byte("ERR ")); ok {
		return nil, false, fmt.Errorf("the source refused: %s", xerr.Excerpt(string(bytes.TrimSpace(text)), maxGitText))
	}
	return line, false, nil
}

func (p *pktReader) fill(b []byte) error {
	_, err := io.ReadFull(&p.r, b)
	switch {
	case err != nil && p.r.N <= 0:
		return errGitTooLarge
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return errGitShort
	}
	return err
}

// sideband is the packfile in the packets of an answer. The first byte of each
// says what the rest is: 1 for data, 2 for progress and 3 for an error.
type sideband struct {
	in   *pktReader
	left []byte
}

func (s *sideband) Read(b []byte) (int, error) {
	for len(s.left) == 0 {
		line, end, err := s.in.next()
		switch {
		case err != nil:
			return 0, err
		case end:
			return 0, errGitShort // readPack stops before the end
		case len(line) == 0:
			continue
		}
		switch line[0] {
		case 1:
			s.left = line[1:]
		case 2:
		case 3:
			return 0, fmt.Errorf("the source failed: %s", xerr.Excerpt(string(bytes.TrimSpace(line[1:])), maxGitText))
		default:
			return 0, errGitPacket
		}
	}
	n := copy(b, s.left)
	s.left = s.left[n:]
	return n, nil
}

// packKinds are the types of whole objects in a pack.
var packKinds = map[byte]string{1: "commit", 2: "tree", 3: "blob", 4: "tag"}

// packRefDelta is an object given as a change of another one. The other form,
// which names that one by its position, is only sent to who asks for it.
const packRefDelta = 7

// packReader collects the objects of a pack.
type packReader struct {
	newHash func() hash.Hash
	budget  int64 // how much more they may take
	objects gitObjects
	waiting map[string][][]byte // deltas by the id of their base, until it is there
	zlib    io.ReadCloser       // one for all objects, as each takes about 40 KB
}

// readPack reads a pack. It does not check the sum at its end, since each object
// is checked by its own id.
func readPack(r *bufio.Reader, limit int64, newHash func() hash.Hash) (gitObjects, error) {
	var head [12]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	if string(head[:4]) != "PACK" || binary.BigEndian.Uint32(head[4:8]) != 2 {
		return nil, errors.New("the source did not send a pack of version 2")
	}
	p := &packReader{newHash: newHash, budget: limit, objects: gitObjects{}, waiting: map[string][][]byte{}}
	for range binary.BigEndian.Uint32(head[8:]) {
		if err := p.readObject(r); err != nil {
			return nil, err
		}
	}
	if len(p.waiting) > 0 {
		return nil, errors.New("the source sent a pack with a missing object")
	}
	return p.objects, nil
}

// spend takes what an object with a content of size bytes needs from the budget.
func (p *packReader) spend(size uint64) error {
	if p.budget < gitObjectCost || size > uint64(p.budget-gitObjectCost) {
		return errGitTooLarge
	}
	p.budget -= gitObjectCost + int64(size)
	return nil
}

func (p *packReader) readObject(r *bufio.Reader) error {
	// The type is in bits 4 to 6 of the first byte and the size in the others,
	// lowest first. Bit 7 says that another byte follows.
	c, err := r.ReadByte()
	if err != nil {
		return err
	}
	kind, size := c>>4&7, uint64(c&15)
	for shift := 4; c&0x80 != 0; shift += 7 {
		if c, err = r.ReadByte(); err != nil {
			return err
		}
		if shift > 53 {
			return errGitTooLarge
		}
		size |= uint64(c&0x7f) << shift
	}
	if err := p.spend(size); err != nil {
		return err
	}
	var base []byte
	if kind == packRefDelta {
		base = make([]byte, p.newHash().Size())
		if _, err := io.ReadFull(r, base); err != nil {
			return err
		}
	} else if packKinds[kind] == "" {
		return fmt.Errorf("the source sent an object of the unknown type %d", kind)
	}
	data, err := p.inflate(r, size)
	if err != nil {
		return err
	}
	if kind != packRefDelta {
		return p.add(gitObject{kind: packKinds[kind], data: data})
	}
	id := hex.EncodeToString(base)
	object, ok := p.objects[id]
	if !ok {
		p.waiting[id] = append(p.waiting[id], data)
		return nil
	}
	return p.addDelta(object, data)
}

// inflate reads one compressed object, whose size must be the announced one.
func (p *packReader) inflate(r *bufio.Reader, size uint64) ([]byte, error) {
	// It reads no further than the end of the object, as r has ReadByte.
	var err error
	if p.zlib == nil {
		p.zlib, err = zlib.NewReader(r)
	} else {
		err = p.zlib.(zlib.Resetter).Reset(r, nil)
	}
	if err != nil {
		return nil, fmt.Errorf("reading an object: %w", err)
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(p.zlib, data); err != nil {
		return nil, fmt.Errorf("reading an object: %w", err)
	}
	switch n, err := p.zlib.Read(make([]byte, 1)); {
	case n != 0:
		return nil, errors.New("the source sent an object that is longer than it said")
	case err != io.EOF:
		return nil, fmt.Errorf("reading an object: %w", err)
	}
	return data, nil
}

// add stores an object, and then those that were waiting for it.
func (p *packReader) add(object gitObject) error {
	added := []gitObject{object}
	for len(added) > 0 {
		object := added[len(added)-1]
		added = added[:len(added)-1]
		h := p.newHash()
		_, _ = fmt.Fprintf(h, "%s %d\x00", object.kind, len(object.data))
		h.Write(object.data)
		id := hex.EncodeToString(h.Sum(nil))
		p.objects[id] = object
		deltas := p.waiting[id]
		delete(p.waiting, id)
		for _, delta := range deltas {
			changed, err := p.change(object, delta)
			if err != nil {
				return err
			}
			added = append(added, changed)
		}
	}
	return nil
}

func (p *packReader) addDelta(base gitObject, delta []byte) error {
	object, err := p.change(base, delta)
	if err != nil {
		return err
	}
	return p.add(object)
}

// change applies a delta: the sizes of the base and of the result, and then
// instructions that copy a part of the base or insert new bytes.
func (p *packReader) change(base gitObject, delta []byte) (gitObject, error) {
	baseSize, n := binary.Uvarint(delta)
	if n <= 0 || baseSize != uint64(len(base.data)) {
		return gitObject{}, errGitDelta
	}
	delta = delta[n:]
	size, n := binary.Uvarint(delta)
	if n <= 0 {
		return gitObject{}, errGitDelta
	}
	delta = delta[n:]
	if err := p.spend(size); err != nil {
		return gitObject{}, err
	}
	out := make([]byte, 0, size)
	for len(delta) > 0 {
		op := delta[0]
		delta = delta[1:]
		var part []byte
		if op&0x80 == 0 { // insert the next op bytes
			if op == 0 || int(op) > len(delta) {
				return gitObject{}, errGitDelta
			}
			part, delta = delta[:op], delta[op:]
		} else { // copy: the bits say which bytes of the offset and length follow
			var fields [7]uint64
			for i := range fields {
				if op&(1<<i) == 0 {
					continue
				}
				if len(delta) == 0 {
					return gitObject{}, errGitDelta
				}
				fields[i], delta = uint64(delta[0]), delta[1:]
			}
			from := fields[0] | fields[1]<<8 | fields[2]<<16 | fields[3]<<24
			length := fields[4] | fields[5]<<8 | fields[6]<<16
			if length == 0 {
				length = 0x10000
			}
			if from+length > uint64(len(base.data)) {
				return gitObject{}, errGitDelta
			}
			part = base.data[from : from+length]
		}
		if uint64(len(out)+len(part)) > size {
			return gitObject{}, errGitDelta
		}
		out = append(out, part...)
	}
	if uint64(len(out)) != size {
		return gitObject{}, errGitDelta
	}
	return gitObject{kind: base.kind, data: out}, nil
}

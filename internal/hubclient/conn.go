package hubclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/pderr"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubupdate"
)

// maxAnswer is the largest message read, as on every other transport.
const maxAnswer = 24 << 20

// Conn is a node as a gRPC connection, so that whatever calls a Manager calls
// one behind a hub without knowing. What goes over the wire is Connect, which is
// what a hub forwards and a node's gateway serves: gRPC itself needs HTTP/2 and
// trailers at every hop, and neither the hub's proxy nor the Manager's side of a
// gateway has them.
//
// A stream one way works, be it the call or its answer. One both ways at once
// does not, which HTTP/1.1 cannot carry: those are terminals and logins, which
// the hub refuses to a token anyway.
type Conn struct {
	client *http.Client
	token  bearer
	base   string
}

var _ grpc.ClientConnInterface = (*Conn)(nil)

// Dial makes the connection to a node, by its name or id. Nothing is sent before
// the first call.
func (l Login) Dial(node string) (*Conn, error) {
	token, err := l.credential()
	if err != nil {
		return nil, err
	}
	client, err := l.client(token, true)
	if err != nil {
		return nil, err
	}
	// A name may look like an id, so it says that it is one.
	if _, err := uuid.Parse(node); err != nil && !strings.HasPrefix(node, "@") {
		node = "@" + node
	}
	return &Conn{client: client, token: token, base: l.Origin + "/c/" + url.PathEscape(node)}, nil
}

// client asks the hub with what as gives. With hint, a refusal that signing in
// again helps with says so.
func (l Login) client(as bearer, hint bool) (*http.Client, error) {
	base, err := l.transport()
	if err != nil {
		return nil, err
	}
	return &http.Client{
		Transport: &authorized{base: base, login: l, token: as, hint: hint},
		// The token is for the hub that was named, and nowhere it points to.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

func (c *Conn) Close() error {
	c.client.CloseIdleConnections()
	return nil
}

// Node is one of the nodes a hub lists.
type Node struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	State        string     `json:"state"`
	LastAttached *time.Time `json:"date_last_attached,omitempty"`
	// KeptAccounts are the profile keys of the accounts there that the hub keeps.
	// Nil is a hub that does not say, being from before this.
	KeptAccounts []string `json:"kept_accounts,omitempty"`
}

// statusPath is where a hub says who a credential is.
const statusPath = "/auth/status"

// Nodes asks the hub for the nodes of whoever is signed in.
func (l Login) Nodes(ctx context.Context) ([]Node, error) {
	var v struct {
		Nodes []Node `json:"nodes"`
	}
	if err := l.get(ctx, "/hub/nodes", &v); err != nil {
		return nil, plain(err)
	}
	if v.Nodes == nil {
		return nil, l.noHub()
	}
	return v.Nodes, nil
}

func (l Login) noHub() error { return fmt.Errorf("%s is not a hub that people sign in to", l.Origin) }

// Owner is whose node one is, which only a hub's administrator is told.
type Owner struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

// NodeUpdate is how one of the nodes is updated, as the hub knows it.
type NodeUpdate struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	State  string            `json:"state"`
	Owner  *Owner            `json:"owner,omitempty"`
	Status *hubupdate.Status `json:"status,omitempty"`
	Seen   *time.Time        `json:"date_seen,omitempty"`
	Update *Update           `json:"update,omitempty"`
}

// Update is the last request to update a node.
type Update struct {
	ID       string     `json:"id"`
	Batch    string     `json:"batch,omitempty"`
	State    string     `json:"state"`
	Target   string     `json:"target"`
	From     string     `json:"from,omitempty"`
	To       string     `json:"to,omitempty"`
	Turns    int        `json:"turns,omitempty"`
	Code     string     `json:"code,omitempty"`
	Reason   string     `json:"reason,omitempty"`
	Expires  time.Time  `json:"date_expires"`
	Finished *time.Time `json:"date_finished,omitempty"`
}

// Updates asks the hub which versions the nodes of whoever is signed in run, and
// what came of updating them.
func (l Login) Updates(ctx context.Context) ([]NodeUpdate, error) {
	var v struct {
		Nodes []NodeUpdate `json:"nodes"`
	}
	if err := l.get(ctx, "/hub/updates", &v); err != nil {
		return nil, plain(err)
	}
	if v.Nodes == nil {
		return nil, l.noHub()
	}
	return v.Nodes, nil
}

func (l Login) get(ctx context.Context, path string, into any) error {
	as, err := l.credential()
	if err != nil {
		return err
	}
	return l.getAs(ctx, as, path, into)
}

func (l Login) getAs(ctx context.Context, as bearer, path string, into any) error {
	client, err := l.client(as, path != statusPath)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.Origin+path, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// A gateway that is no hub answers this path with its page.
	if kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type")); kind != "application/json" ||
		json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(into) != nil {
		return l.noHub()
	}
	return nil
}

// plain is an error in the hub's words alone, without the URL and the code that
// were put around them on the way.
func plain(err error) error {
	var said *connect.Error
	if errors.As(err, &said) {
		return said.Unwrap()
	}
	return err
}

// authorized shows the token with each request, and turns what the hub itself
// refuses into an error in the hub's words. A node's own answers pass as they
// are: those are Connect's, errors too.
type authorized struct {
	base  *http.Transport
	login Login
	token bearer
	hint  bool
}

func (t *authorized) CloseIdleConnections() { t.base.CloseIdleConnections() }

// signIn is what to do about a refusal that signing in again helps with.
func (t *authorized) signIn() string {
	if !t.hint {
		return ""
	}
	return ". Run cxz auth login " + t.login.Origin
}

// unsent is why there is nothing to ask the hub with.
func (t *authorized) unsent(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, authoidc.ErrNotSignedIn):
		return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("%w%s", ErrNoLogin, t.signIn()))
	case errors.Is(err, authoidc.ErrIssuerUnavailable):
		return connect.NewError(connect.CodeUnavailable, errors.New("could not renew the sign-in to the hub: its issuer did not answer"))
	}
	return connect.NewError(connect.CodeUnauthenticated, err)
}

// sentKey is where a request's context has room for the token it went with.
type sentKey struct{}

func (t *authorized) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	token, err := t.token(r.Context())
	if err != nil {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, t.unsent(r.Context(), err)
	}
	if sent, ok := r.Context().Value(sentKey{}).(*string); ok {
		*sent = token
	}
	r.Header.Set("Authorization", "Bearer "+token)
	var sending *untilAnswered
	if r.Body != nil && r.ContentLength < 0 {
		sending = &untilAnswered{ReadCloser: r.Body}
		r.Body = sending
	}
	res, err := t.base.RoundTrip(r)
	if sending != nil {
		if err == nil {
			// Read here, for the caller comes to it only after it has sent
			// what it is sending, and it is stuck in that when the hub does
			// not read any more. By then the hub has closed the connection.
			begun := &bytes.Buffer{}
			_, _ = begun.ReadFrom(io.LimitReader(res.Body, maxAnswer+64<<10))
			// An error, or the end, is what the body goes on to say.
			res.Body = &readAhead{Reader: io.MultiReader(begun, res.Body), Closer: res.Body}
		}
		sending.answered.Store(true)
	}
	if err != nil {
		if r.Context().Err() != nil {
			return nil, err
		}
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("reach hub %s: %w", t.login.Origin, err))
	}
	kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode == http.StatusOK || (strings.HasPrefix(kind, "application/") && strings.HasPrefix(r.URL.Path, "/c/")) {
		return res, nil
	}
	defer res.Body.Close()
	said := http.StatusText(res.StatusCode)
	if kind == "text/plain" {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		// A JWT can be longer than the part read. Even a prefix of
		// an echoed credential is not part of a diagnostic.
		if text := printable(string(b)); text != "" && !strings.Contains(text, token[:min(len(token), 12)]) {
			said = text
		}
	}
	reason, _ := attach.ParseReason(res.Header.Get(attach.ReasonHeader))
	code := connect.CodeUnknown
	switch res.StatusCode {
	case http.StatusUnauthorized:
		code = connect.CodeUnauthenticated
		if reason != notAdmitted {
			said += t.signIn()
		}
	case http.StatusForbidden:
		code = connect.CodePermissionDenied
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		code = connect.CodeUnimplemented
	case http.StatusRequestEntityTooLarge:
		code = connect.CodeResourceExhausted
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		code = connect.CodeUnavailable
	}
	refused := connect.NewError(code, fmt.Errorf("hub %s: %s", t.login.Host(), said))
	if reason != (attach.Reason{}) {
		if d, err := connect.NewErrorDetail(&errdetails.ErrorInfo{Domain: reason.Domain, Reason: reason.Reason}); err == nil {
			refused.AddDetail(d)
		}
	}
	return nil, refused
}

// notAdmitted is somebody whom signing in again does not help. The words are
// those of roster's relying package.
var notAdmitted = attach.Reason{Domain: "roster", Reason: "NOT_ADMITTED"}

// readAhead is an answer of which the beginning, or all, was read already.
type readAhead struct {
	io.Reader
	io.Closer
}

// untilAnswered ends a request's body once there is an answer, all of it: one
// that has only begun can be from a node that still reads. A node that
// refuses a stream says so without reading the rest of it and closes the
// connection. Going on to send would fail, and HTTP/1.1's Transport then drops
// the answer that says why.
type untilAnswered struct {
	io.ReadCloser
	answered atomic.Bool
}

func (b *untilAnswered) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.answered.Load() {
		return 0, io.EOF
	}
	return n, err
}

func printable(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, strings.ToValidUTF8(s, "?")))
}

// frame is a message as it is on the wire. The caller has the types; Connect's
// client would want them at compile time.
type frame struct{ data []byte }

type frames struct{}

func (frames) Name() string                  { return "proto" }
func (frames) Marshal(v any) ([]byte, error) { return v.(*frame).data, nil }
func (frames) Unmarshal(b []byte, v any) error {
	v.(*frame).data = bytes.Clone(b) // b is Connect's to use again
	return nil
}

func (c *Conn) procedure(method string) *connect.Client[frame, frame] {
	return connect.NewClient[frame, frame](c.client, c.base+method, connect.WithCodec(frames{}), connect.WithReadMaxBytes(maxAnswer))
}

func request(ctx context.Context, message any) (*connect.Request[frame], error) {
	m, ok := message.(proto.Message)
	if !ok {
		return nil, grpcstatus.Errorf(codes.Internal, "%T is no protobuf message", message)
	}
	data, err := proto.Marshal(m)
	if err != nil {
		return nil, grpcstatus.Error(codes.Internal, err.Error())
	}
	req := connect.NewRequest(&frame{data})
	setHeader(ctx, req.Header())
	return req, nil
}

func setHeader(ctx context.Context, h http.Header) {
	md, _ := metadata.FromOutgoingContext(ctx)
	for name, values := range md {
		for _, v := range values {
			if strings.HasSuffix(name, "-bin") {
				v = connect.EncodeBinaryHeader([]byte(v))
			}
			h.Add(name, v) // authorization is replaced; see [authorized]
		}
	}
}

func read(f *frame, into any) error {
	m, ok := into.(proto.Message)
	if !ok {
		return grpcstatus.Errorf(codes.Internal, "%T is no protobuf message", into)
	}
	if err := proto.Unmarshal(f.data, m); err != nil {
		return grpcstatus.Error(codes.Internal, "the node's answer is not readable: "+err.Error())
	}
	return nil
}

func (c *Conn) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	req, err := request(ctx, args)
	if err != nil {
		return err
	}
	res, err := c.procedure(method).CallUnary(ctx, req)
	if err != nil {
		return asStatus(err)
	}
	for _, o := range opts {
		switch o := o.(type) {
		case grpc.HeaderCallOption:
			*o.HeaderAddr = asMetadata(res.Header())
		case grpc.TrailerCallOption:
			*o.TrailerAddr = asMetadata(res.Trailer())
		}
	}
	return read(res.Msg, reply)
}

func (c *Conn) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, _ ...grpc.CallOption) (grpc.ClientStream, error) {
	if desc.ClientStreams && !desc.ServerStreams {
		s := &upload{ctx: ctx, out: c.procedure(method).CallClientStream(ctx)}
		setHeader(ctx, s.out.RequestHeader())
		return s, nil
	}
	if desc.ClientStreams {
		// Not Unimplemented, which callers take for a Manager to be updated.
		return nil, grpcstatus.Errorf(codes.FailedPrecondition, "%s is not available through a hub; use a direct connection to the machine", method[strings.LastIndexByte(method, '/')+1:])
	}
	s := &stream{token: c.token, client: c.procedure(method), opened: make(chan struct{})}
	s.ctx = context.WithValue(ctx, sentKey{}, &s.with)
	return s, nil
}

// stream is an answer in many messages to one request.
type stream struct {
	ctx    context.Context
	client *connect.Client[frame, frame]
	token  bearer
	with   string // the token it was opened with, once it is opened

	sent   bool
	opened chan struct{}
	in     *connect.ServerStreamForClient[frame]
	err    error
}

// SendMsg does not wait for the node: a stream with nothing to say yet answers
// nothing, not even that it is one.
func (s *stream) SendMsg(message any) error {
	if s.sent {
		return grpcstatus.Error(codes.Internal, "a second request on a stream that takes one")
	}
	req, err := request(s.ctx, message)
	if err != nil {
		return err
	}
	s.sent = true
	go func() {
		defer close(s.opened)
		s.in, s.err = s.client.CallServerStream(s.ctx, req)
	}()
	return nil
}

func (s *stream) CloseSend() error         { return nil }
func (s *stream) Context() context.Context { return s.ctx }

func (s *stream) wait() error {
	select {
	case <-s.opened:
		return s.err
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

func (s *stream) RecvMsg(message any) error {
	if err := s.wait(); err != nil {
		return asStatus(err)
	}
	if s.in.Receive() {
		return read(s.in.Msg(), message)
	}
	err := s.in.Err()
	_ = s.in.Close()
	if err == nil {
		return io.EOF
	}
	if s.outlived(err) {
		return pderr.Refusef(pderr.CredentialExpired, "the hub ended the stream with the sign-in's token, which is renewed since")
	}
	return asStatus(err)
}

// outlived reports a stream that broke off after the token it was opened with
// was renewed: a hub ends a stream with its token. Opened again it goes on.
func (s *stream) outlived(err error) bool {
	if s.ctx.Err() != nil || connect.IsWireError(err) {
		return false
	}
	now, err := s.token(s.ctx)
	return err == nil && now != s.with
}

func (s *stream) Header() (metadata.MD, error) {
	if err := s.wait(); err != nil {
		return nil, asStatus(err)
	}
	return asMetadata(s.in.ResponseHeader()), nil
}

func (s *stream) Trailer() metadata.MD {
	if s.wait() != nil {
		return nil
	}
	return asMetadata(s.in.ResponseTrailer())
}

// upload is a request in many messages with one answer.
type upload struct {
	ctx context.Context
	out *connect.ClientStreamForClient[frame, frame]
	res *connect.Response[frame]
}

func (s *upload) SendMsg(message any) error {
	m, ok := message.(proto.Message)
	if !ok {
		return grpcstatus.Errorf(codes.Internal, "%T is no protobuf message", message)
	}
	data, err := proto.Marshal(m)
	if err != nil {
		return grpcstatus.Error(codes.Internal, err.Error())
	}
	if err = s.out.Send(&frame{data}); errors.Is(err, io.EOF) {
		// It was answered already. The answer says why.
		return io.EOF
	} else if err != nil {
		return asStatus(err)
	}
	return nil
}

func (s *upload) CloseSend() error         { return nil }
func (s *upload) Context() context.Context { return s.ctx }

func (s *upload) RecvMsg(message any) error {
	if s.res != nil {
		return io.EOF
	}
	res, err := s.out.CloseAndReceive()
	if err != nil {
		return asStatus(err)
	}
	s.res = res
	return read(res.Msg, message)
}

func (s *upload) Header() (metadata.MD, error) {
	if s.res == nil {
		return nil, nil
	}
	return asMetadata(s.res.Header()), nil
}

func (s *upload) Trailer() metadata.MD {
	if s.res == nil {
		return nil
	}
	return asMetadata(s.res.Trailer())
}

func asMetadata(h http.Header) metadata.MD {
	md := metadata.MD{}
	for name, values := range h {
		md.Append(name, values...)
	}
	return md
}

// asStatus is an error as gRPC's callers know one. The codes are the same
// numbers in both.
func asStatus(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		var said *connect.Error
		if !errors.As(err, &said) {
			return grpcstatus.FromContextError(err).Err()
		}
	}
	var said *connect.Error
	if !errors.As(err, &said) {
		if _, ok := grpcstatus.FromError(err); ok {
			return err
		}
		return grpcstatus.Error(codes.Unavailable, err.Error())
	}
	v := &status.Status{Code: int32(said.Code()), Message: said.Message()}
	for _, d := range said.Details() {
		v.Details = append(v.Details, &anypb.Any{TypeUrl: "type.googleapis.com/" + d.Type(), Value: d.Bytes()})
	}
	return grpcstatus.FromProto(v).Err()
}

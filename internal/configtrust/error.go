package configtrust

import (
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"strings"
)

const Prefix = "devcontainer configuration requires explicit trust:\n"
const Suffix = "inspect these settings and explicitly pass --trust-config if trusted (configuration values omitted)"

// Class says what kind of access a finding is about, for a client that marks or
// translates it. A client shows a class it does not know as [Unknown].
type Class string

const (
	Path      Class = "path"      // a path of the host
	Command   Class = "command"   // something runs on the host
	Engine    Class = "engine"    // the host's Docker
	Privilege Class = "privilege" // more than a container may do
	Namespace Class = "namespace" // a namespace or network that is not its own
	Data      Class = "data"      // what belongs to cxz or to another container
	Unknown   Class = "unknown"   // cxz cannot tell
)

// Required is the question. Classes has one for each of Findings, or is nil.
type Required struct {
	Findings []string
	Classes  []Class
}

func (e *Required) Error() string { return Prefix + strings.Join(e.Findings, "\n") + "\n" + Suffix }
func (e *Required) GRPCStatus() *status.Status {
	s := status.New(codes.FailedPrecondition, e.Error())
	info := &errdetails.ErrorInfo{Domain: "cxz.config", Reason: "TRUST_REQUIRED"}
	if len(e.Classes) > 0 && len(e.Classes) == len(e.Findings) {
		names := make([]string, len(e.Classes))
		for i, v := range e.Classes {
			names[i] = string(v)
		}
		// In the order of the lines between Prefix and Suffix.
		info.Metadata = map[string]string{"classes": strings.Join(names, ",")}
	}
	detailed, err := s.WithDetails(info)
	if err != nil {
		return s
	}
	return detailed
}
func IsRequired(err error) bool {
	if err == nil {
		return false
	}
	st := status.Convert(err)
	for _, v := range st.Details() {
		if info, ok := v.(*errdetails.ErrorInfo); ok && info.Domain == "cxz.config" && info.Reason == "TRUST_REQUIRED" {
			return true
		}
	}
	// Older managers returned this exact diagnostic as Unknown, without details.
	return st.Code() == codes.Unknown && strings.Contains(st.Message(), Prefix) && strings.HasSuffix(st.Message(), Suffix)
}

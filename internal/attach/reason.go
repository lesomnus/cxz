package attach

import (
	"strings"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/status"
)

// ReasonHeader says why a hub did not take a program's credential, as DOMAIN/REASON.
// The answer's body is for a person to read.
const ReasonHeader = "Cxz-Refusal"

// Reason is a google.rpc.ErrorInfo's two words.
type Reason struct{ Domain, Reason string }

func (r Reason) String() string { return r.Domain + "/" + r.Reason }

// ParseReason reads a [ReasonHeader].
func ParseReason(s string) (Reason, bool) {
	domain, reason, ok := strings.Cut(s, "/")
	return Reason{domain, reason}, ok && domain != "" && reason != ""
}

// ReasonOf is the reason an error carries, or none.
func ReasonOf(err error) Reason {
	for _, d := range status.Convert(err).Details() {
		if v, ok := d.(*errdetails.ErrorInfo); ok {
			return Reason{v.GetDomain(), v.GetReason()}
		}
	}
	return Reason{}
}

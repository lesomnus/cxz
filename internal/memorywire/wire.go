// Package memorywire carries project memory and retained agent data through
// short-lived volume helpers.
package memorywire

import (
	"encoding/json"
	"io"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Request struct {
	Project *api.Project
	Method  string
	Data    json.RawMessage
}

type reply[T any] struct {
	Data  T
	Code  codes.Code
	Error string
}

// The helper answered the call even when the operation was refused. Reserve a
// failed process for problems with the helper itself or its container.
func WriteReply[T any](out io.Writer, v T, err error) error {
	var r reply[T]
	if err != nil {
		st := status.Convert(err)
		r.Code, r.Error = st.Code(), st.Message()
	} else {
		r.Data = v
	}
	return json.NewEncoder(out).Encode(r)
}

func ReadReply(data []byte) (json.RawMessage, error) {
	var r reply[json.RawMessage]
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	if r.Code != codes.OK {
		return nil, status.Error(r.Code, r.Error)
	}
	return r.Data, nil
}

// Command docker is the docker command that binaries under test find. It asks
// the engine in the test's own process, and is a program of its own so that it
// starts at once: a Manager runs many of them in one look at its updates.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
)

func main() {
	socket := strings.TrimPrefix(os.Getenv("DOCKER_HOST"), "unix://")
	client := http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	body, _ := json.Marshal(os.Args[1:])
	var answer struct{ Out, Err string }
	res, err := client.Post("http://docker/shim", "application/json", bytes.NewReader(body))
	if err == nil {
		err = json.NewDecoder(res.Body).Decode(&answer)
	}
	if err != nil {
		answer.Err = err.Error()
	}
	fmt.Print(answer.Out)
	if answer.Err != "" {
		fmt.Fprintln(os.Stderr, answer.Err)
		os.Exit(1)
	}
}

package image

import (
	"context"
	"errors"
	"io"
	"testing"
)

type fake struct {
	out string
	err error
}

func (f fake) LookPath(string) (string, error) { return "", nil }
func (f fake) Output(context.Context, string, ...string) (string, error) {
	return f.out, f.err
}
func (f fake) Stream(context.Context, func(io.Reader) error, io.Writer, string, ...string) error {
	return errors.New("not used")
}

func TestInspect(t *testing.T) {
	cases := []struct {
		name string
		f    fake
		want Info
	}{
		{"ours", fake{out: "sha256:abc v0.3.0"}, Info{Present: true, ID: "sha256:abc", Version: "v0.3.0"}},
		{"base image label", fake{out: "sha256:abc 26.04"}, Info{Present: true, ID: "sha256:abc"}},
		{"no label", fake{out: "sha256:abc <no value>"}, Info{Present: true, ID: "sha256:abc"}},
		{"missing", fake{err: errors.New("no such image")}, Info{}},
	}
	for _, c := range cases {
		if got := Inspect(context.Background(), c.f, "img"); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

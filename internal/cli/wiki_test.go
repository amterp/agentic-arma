package cli_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/wiki"
	snap "github.com/amterp/go-snap"
)

func TestWiki(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "ARCHIVE"}},
		Actions: []snap.Action{{Name: "RUN", Args: -1}},
		Outputs: []snap.Output{
			{Name: "STDOUT", PerStep: true},
			{Name: "STDERR", PerStep: true},
			{Name: "EXIT", PerStep: true, Int: true},
			{Name: "REQUESTS", Int: true},
		},
		Run: runWikiCase,
	}
	snap.Run(t, "testdata/wiki", &suite)
}

func runWikiCase(t *testing.T, c *snap.Case) {
	cache := t.TempDir()
	fixture := buildWikiArchive(t, "")
	requests := 0
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "codeload.github.com" ||
			!strings.HasSuffix(r.URL.Path, "/"+wiki.Revision) {
			t.Fatalf("unexpected archive request %s %s", r.Method, r.URL)
		}
		archive := fixture
		if kind := c.Text("ARCHIVE"); requests > 1 && kind != "" {
			archive = buildWikiArchive(t, kind)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(archive))}, nil
	})}
	deps := cli.Dependencies{
		HTTP:     client,
		CacheDir: func() (string, error) { return cache, nil },
	}
	for _, step := range c.Steps() {
		var stdout, stderr bytes.Buffer
		code := cli.Run(t.Context(), step.Args, &stdout, &stderr, deps)
		step.Out("STDOUT", stdout.String())
		step.Out("STDERR", stderr.String())
		step.OutInt("EXIT", code)
	}
	c.OutInt("REQUESTS", requests)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func buildWikiArchive(t *testing.T, kind string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	compressed := gzip.NewWriter(&buffer)
	archive := tar.NewWriter(compressed)
	add := func(path, data string) {
		t.Helper()
		if err := archive.WriteHeader(&tar.Header{Name: path, Mode: 0o600, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(archive, data); err != nil {
			t.Fatal(err)
		}
	}
	root := "arma3-wiki-" + wiki.Revision + "/"
	add(root+"commands/paintNebula.yml", `name: paintNebula
description: "Invented description.\nInvented second line."
alias: [tintNebula]
argument_loc: Global
effect_loc: Local
syntax:
- call: !Unary cloud
  params:
  - name: cloud
    type: Object
  ret: [Boolean, Whether the sketch changed.]
- call: !Binary
  - cloud
  - [red, green]
  params:
  - name: cloud
    type: Object
  - name: red
    type: Number
  - name: green
    type: Number
    optional: true
    default: '0'
  ret:
  - !ArrayUnsized
    typ: Number
  - Colors applied to the sketch.
  effect: Global
`)
	add(root+"events/eden/NebulaPainted.yml", `id: NebulaPainted
argument_loc: Local
params:
- name: canvas
  type: Object
`)
	if kind == "truncated refresh" {
		if err := archive.Flush(); err != nil {
			t.Fatal(err)
		}
	} else {
		add(root+"commands/eraseNebula.yml", `name: eraseNebula
syntax:
- call: Nular
  params: []
  ret: [Nothing, null]
`)
		if kind == "invalid refresh" {
			add(root+"commands/broken.yml", "name: [unterminated")
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

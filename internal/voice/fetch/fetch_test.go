package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// server answers every request with one body and counts the requests.
type server struct {
	body     []byte
	status   int
	requests int
}

func (s *server) Do(request *http.Request) (*http.Response, error) {
	s.requests++
	status := s.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(bytes.NewReader(s.body)), Request: request}, nil
}

func fixture(t *testing.T, name string) ([]byte, Asset) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return data, Asset{
		Name: "engine", Version: "1", URL: "https://example.invalid/" + name,
		SizeBytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:]), License: "test",
		Skip: []string{"espeak-ng-data"}, Probe: "model.onnx",
	}
}

func store(t *testing.T) Store {
	t.Helper()
	return Store{Dir: filepath.Join(t.TempDir(), "voice")}
}

func TestFetchInstallsOnceAndSkipsWhatItShouldNot(t *testing.T) {
	data, asset := fixture(t, "good.tar.bz2")
	s, srv := store(t), &server{body: data}
	result, err := s.Fetch(context.Background(), srv, asset, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Downloaded || result.Path != filepath.Join(s.Dir, "engine-1-"+asset.SHA256[:12]) {
		t.Fatalf("result = %+v", result)
	}
	tool, err := os.Stat(filepath.Join(result.Path, "bin", "tts"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && tool.Mode().Perm()&0o100 == 0 {
		t.Errorf("the engine lost its executable bit: %v", tool.Mode())
	}
	if _, err := os.Stat(filepath.Join(result.Path, "espeak-ng-data")); !os.IsNotExist(err) {
		t.Errorf("the skipped directory was installed: %v", err)
	}
	entries, _ := os.ReadDir(s.Dir)
	if len(entries) != 1 {
		t.Errorf("the store holds %d entries; the temporary files should be gone", len(entries))
	}
	again, err := s.Fetch(context.Background(), srv, asset, DefaultLimits)
	if err != nil || again.Downloaded || srv.requests != 1 {
		t.Errorf("a second fetch downloaded again: %+v, %v, %d requests", again, err, srv.requests)
	}
}

func TestFetchInstallsOnlyWhatAKeepListNames(t *testing.T) {
	data, asset := fixture(t, "good.tar.bz2")
	asset.Keep, asset.Probe = []string{"bin/tts"}, "bin/tts"
	result, err := store(t).Fetch(context.Background(), &server{body: data}, asset, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(result.Path, "bin", "tts")); err != nil {
		t.Errorf("the kept file was not installed: %v", err)
	}
	if entries, _ := os.ReadDir(result.Path); len(entries) != 1 || entries[0].Name() != "bin" {
		t.Errorf("the install holds %v; only bin/tts was kept", entries)
	}
}

func TestSizeLimitsCountOnlyWhatIsInstalled(t *testing.T) {
	data, asset := fixture(t, "good.tar.bz2")
	tight := Limits{TotalBytes: 6, FileBytes: 6, Entries: 100} // model.onnx is 6 bytes, bin/tts 9
	asset.Keep, asset.Probe = []string{"model.onnx"}, "model.onnx"
	if _, err := store(t).Fetch(context.Background(), &server{body: data}, asset, tight); err != nil {
		t.Errorf("a file that is not installed counted against the limits: %v", err)
	}
	asset.Keep, asset.Probe = []string{"bin/tts"}, "bin/tts"
	if _, err := store(t).Fetch(context.Background(), &server{body: data}, asset, tight); err == nil || !strings.Contains(err.Error(), "over the 6-byte limit") {
		t.Errorf("an installed file over the limit gave %v", err)
	}
}

func TestFetchRefusesWhatIsNotThePinnedRelease(t *testing.T) {
	data, asset := fixture(t, "good.tar.bz2")
	cases := map[string]struct {
		body  []byte
		asset Asset
		want  string
	}{
		"bad hash":  {data, func() Asset { a := asset; a.SHA256 = strings.Repeat("0", 64); return a }(), "its SHA-256 is"},
		"too short": {data[:len(data)-1], asset, "the pinned release has"},
		"too long":  {append(append([]byte{}, data...), 0), asset, "the pinned release has"},
	}
	for name, c := range cases {
		s := store(t)
		_, err := s.Fetch(context.Background(), &server{body: c.body}, c.asset, DefaultLimits)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
		if entries, _ := os.ReadDir(s.Dir); len(entries) != 0 {
			t.Errorf("%s: a refused download left %d entries", name, len(entries))
		}
	}
	if _, err := store(t).Fetch(context.Background(), &server{status: http.StatusNotFound}, asset, DefaultLimits); err == nil || !strings.Contains(err.Error(), "Not Found") {
		t.Errorf("a 404 gave %v", err)
	}
}

func TestFetchRefusesUnsafeArchives(t *testing.T) {
	cases := map[string]struct {
		file   string
		limits Limits
		want   string
	}{
		"link":      {"link.tar.bz2", DefaultLimits, "not a regular file or directory"},
		"traversal": {"traversal.tar.bz2", DefaultLimits, "climbs out"},
		"two tops":  {"two-top.tar.bz2", DefaultLimits, "more than one top-level directory"},
		"big file":  {"big.tar.bz2", Limits{TotalBytes: 1 << 20, FileBytes: 1024, Entries: 100}, "over the 1024-byte limit"},
		"too many":  {"good.tar.bz2", Limits{TotalBytes: 1 << 20, FileBytes: 1 << 20, Entries: 3}, "more than 3 entries"},
	}
	for name, c := range cases {
		data, asset := fixture(t, c.file)
		s := store(t)
		_, err := s.Fetch(context.Background(), &server{body: data}, asset, c.limits)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
		if entries, _ := os.ReadDir(s.Dir); len(entries) != 0 {
			t.Errorf("%s: a refused archive left %d entries", name, len(entries))
		}
	}
}

func TestFetchClearsWhatAnInterruptedFetchLeft(t *testing.T) {
	data, asset := fixture(t, "good.tar.bz2")
	s := store(t)
	for _, leftover := range []string{".tmp-abc/bin", ".download-123"} {
		if err := os.MkdirAll(filepath.Join(s.Dir, leftover), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Fetch(context.Background(), &server{body: data}, asset, DefaultLimits); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(s.Dir)
	if len(entries) != 1 || entries[0].Name() != asset.Dir() {
		t.Errorf("the store holds %v", entries)
	}
}

func TestOpenStoreRefusesAGitCheckout(t *testing.T) {
	cache := t.TempDir()
	if err := os.Mkdir(filepath.Join(cache, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(cache); err == nil || !strings.Contains(err.Error(), "inside the git checkout") {
		t.Fatalf("err = %v", err)
	}
}

func TestEntryName(t *testing.T) {
	for _, bad := range []string{"/abs", `a\b`, "a/../b", "a/./b", "a/CON", "a/b."} {
		if _, err := entryName(bad); err == nil {
			t.Errorf("entryName(%q) was accepted", bad)
		}
	}
	for raw, want := range map[string]string{"./a/b": "a/b", "a/b/": "a/b"} {
		if got, err := entryName(raw); err != nil || got != want {
			t.Errorf("entryName(%q) = %q, %v", raw, got, err)
		}
	}
}

func TestEveryPinIsComplete(t *testing.T) {
	for _, asset := range []Asset{engines["windows/amd64"], engines["linux/amd64"], Model} {
		if len(asset.SHA256) != 64 || asset.SizeBytes <= 0 || !strings.HasPrefix(asset.URL, "https://github.com/k2-fsa/sherpa-onnx/releases/download/") || asset.Probe == "" || asset.License == "" {
			t.Errorf("incomplete pin: %+v", asset)
		}
		if !asset.installs(asset.Probe) {
			t.Errorf("%s does not install its own probe %s", asset.URL, asset.Probe)
		}
	}
}

// A shared Windows build loads onnxruntime.dll, and Windows ML's older copy
// in System32 wins over the one in the archive.
func TestTheWindowsEngineIsTheStaticBuild(t *testing.T) {
	if url := engines["windows/amd64"].URL; !strings.Contains(url, "-win-x64-static-") {
		t.Errorf("the Windows engine is %s, not a static build", url)
	}
}

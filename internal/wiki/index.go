package wiki

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	Revision = "172ac2ac9c6c4cea695dfeda0d17353913bdd9d3"
	Date     = "2026-11-10"

	archiveURL      = "https://codeload.github.com/acemod/arma3-wiki/tar.gz/" + Revision
	archiveRoot     = "arma3-wiki-" + Revision
	maxArchiveBytes = 8 << 20
	maxIndexBytes   = 64 << 20
	maxRecordBytes  = 32 << 10
	maxRecords      = 6000
)

var ErrUnavailable = errors.New("wiki index unavailable")

type Downloader interface {
	Do(*http.Request) (*http.Response, error)
}

type Index struct {
	Records []Record `json:"records"`
}

type Counts struct {
	Commands int
	Events   int
}

func Fetch(ctx context.Context, client Downloader, cache string) (Counts, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, archiveURL, nil)
	if err != nil {
		return Counts{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return Counts{}, fmt.Errorf("download wiki archive: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Counts{}, fmt.Errorf("wiki archive returned HTTP %d", response.StatusCode)
	}
	archive, err := readLimited(response.Body, maxArchiveBytes)
	if err != nil {
		return Counts{}, fmt.Errorf("read wiki archive: %w", err)
	}
	index, counts, err := readArchive(archive)
	if err != nil {
		return Counts{}, fmt.Errorf("read wiki archive: %w", err)
	}
	if err := index.save(cache); err != nil {
		return Counts{}, fmt.Errorf("write wiki index: %w", err)
	}
	return counts, nil
}

func readArchive(archive []byte) (Index, Counts, error) {
	compressed, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return Index{}, Counts{}, err
	}
	defer compressed.Close()
	expanded := &io.LimitedReader{R: compressed, N: maxIndexBytes + 1}
	input := tar.NewReader(completeTar{Reader: expanded})
	var index Index
	var counts Counts
	seen := make(map[string]bool)
	for {
		header, err := input.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Index{}, Counts{}, err
		}
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		parts := strings.Split(header.Name, "/")
		if parts[0] != archiveRoot || path.Clean(header.Name) != strings.TrimSuffix(header.Name, "/") {
			return Index{}, Counts{}, fmt.Errorf("unexpected archive path %q", header.Name)
		}
		if header.Typeflag == tar.TypeDir {
			continue
		}
		if header.Typeflag != tar.TypeReg {
			return Index{}, Counts{}, fmt.Errorf("unexpected archive entry type at %q", header.Name)
		}
		if path.Ext(header.Name) != ".yml" {
			continue
		}
		var namespace string
		switch {
		case len(parts) == 3 && parts[1] == "commands":
			counts.Commands++
		case len(parts) == 4 && parts[1] == "events":
			namespace = parts[2]
			counts.Events++
		default:
			return Index{}, Counts{}, fmt.Errorf("unexpected wiki record path %q", header.Name)
		}
		if seen[header.Name] || len(seen) >= maxRecords {
			return Index{}, Counts{}, fmt.Errorf("duplicate or excess wiki records")
		}
		seen[header.Name] = true
		data, err := readLimited(input, maxRecordBytes)
		if err != nil {
			return Index{}, Counts{}, err
		}
		record, err := parseRecord(data, namespace)
		if err != nil {
			return Index{}, Counts{}, fmt.Errorf("parse wiki record %q: %w", header.Name, err)
		}
		index.Records = append(index.Records, record)
	}
	if _, err := io.Copy(io.Discard, expanded); err != nil {
		return Index{}, Counts{}, err
	}
	if expanded.N == 0 || counts.Commands == 0 || counts.Events == 0 {
		return Index{}, Counts{}, fmt.Errorf("oversize or incomplete wiki archive")
	}
	slices.SortStableFunc(index.Records, func(a, b Record) int {
		return strings.Compare(recordKey(a), recordKey(b))
	})
	return index, counts, nil
}

type completeTar struct{ io.Reader }

func (r completeTar) Read(p []byte) (int, error) {
	// archive/tar accepts bare EOF between entries. Require the tar end blocks.
	n, err := r.Reader.Read(p)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func readLimited(r io.Reader, max int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err == nil && int64(len(data)) > max {
		return nil, fmt.Errorf("input exceeds %d bytes", max)
	}
	return data, err
}

func recordKey(r Record) string {
	return strings.ToLower(r.Name) + "\x00" + r.Kind + "\x00" + r.Namespace
}

func (index Index) save(cache string) error {
	data, err := json.Marshal(index)
	if err != nil {
		return err
	}
	if len(data) > maxIndexBytes {
		return fmt.Errorf("index exceeds %d bytes", maxIndexBytes)
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(cache, "wiki-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(data)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), indexPath(cache))
}

func indexPath(cache string) string {
	return filepath.Join(cache, "wiki-v1-"+Revision+".json")
}

func Open(cache string) (Index, error) {
	file, err := os.Open(indexPath(cache))
	if err != nil {
		return Index{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer file.Close()
	data, err := readLimited(file, maxIndexBytes)
	if err != nil {
		return Index{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var index Index
	if err := json.Unmarshal(data, &index); err != nil || len(index.Records) == 0 || len(index.Records) > maxRecords {
		return Index{}, fmt.Errorf("%w: invalid cache", ErrUnavailable)
	}
	return index, nil
}

func (index Index) Search(query, kind string) (exact, partial []Record) {
	query = strings.ToLower(query)
	for _, record := range index.Records {
		if kind != "" && record.Kind != kind {
			continue
		}
		names := append([]string{record.Name}, record.Aliases...)
		matches, contains := false, false
		for _, name := range names {
			name = strings.ToLower(name)
			matches = matches || name == query
			contains = contains || strings.Contains(name, query)
		}
		if matches {
			exact = append(exact, record)
		} else if contains {
			partial = append(partial, record)
		}
	}
	return exact, partial
}

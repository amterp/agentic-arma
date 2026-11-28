package gamelog

import (
	"bytes"
	"io"
	"regexp"
	"strings"
)

const (
	maxScanBytes   = 256 * 1024
	maxRecordBytes = 8 * 1024
	maxTextBytes   = 16 * 1024
)

var (
	timestampPrefix  = regexp.MustCompile(`^[0-9]{1,2}:[0-9]{2}:[0-9]{2}[ \t]+`)
	partialTimestamp = regexp.MustCompile(`^[0-9]{1,2}(?::[0-9]{0,2}){0,2}$`)
)

func readPage(file io.ReaderAt, opts Options, page *Page) error {
	startByte := page.StartByte
	page.NextByte = startByte
	sizeBytes := min(page.SizeBytes-startByte, maxScanBytes)
	if sizeBytes == 0 {
		return nil
	}
	data := make([]byte, sizeBytes)
	if _, err := file.ReadAt(data, startByte); err != nil {
		return err
	}
	atEOF := startByte+sizeBytes == page.SizeBytes
	if startByte > 0 {
		var previous [1]byte
		if _, err := file.ReadAt(previous[:], startByte-1); err != nil {
			return err
		}
		if previous[0] != '\n' {
			end := lineEnd(data)
			if end == 0 {
				end = len(data)
			}
			page.consume(data[:end], true)
			data = data[end:]
		}
	}
	needle := []byte(opts.Search)
	var textBytes int
	for len(data) > 0 && len(page.Entries) < opts.Limit {
		end := lineEnd(data)
		if end == 0 && len(data) <= maxRecordBytes {
			page.Pending = atEOF
			break
		}
		if end == 0 || end > maxRecordBytes {
			if end == 0 {
				end = len(data)
			}
			page.consume(data[:end], true)
			data = data[end:]
			continue
		}
		match := true
		if opts.Errors {
			blockEnd, result := scriptErrorBlock(data, end, atEOF)
			switch result {
			case errorComplete:
				end = blockEnd
			case errorPending:
				page.Pending = atEOF
				page.More = !atEOF
				return nil
			case errorOversized:
				page.consume(data[:blockEnd], true)
				data = data[blockEnd:]
				continue
			default:
				match = false
			}
		} else if len(needle) > 0 {
			match = bytes.Contains(lineText(data[:end]), needle)
		}
		if match {
			body := lineText(data[:end])
			if textBytes+len(body) > maxTextBytes {
				break
			}
			page.Entries = append(page.Entries, Entry{
				StartByte: page.NextByte, EndByte: page.NextByte + int64(end),
				Text: strings.ToValidUTF8(string(body), "\uFFFD"),
			})
			textBytes += len(body)
		}
		page.consume(data[:end], false)
		data = data[end:]
	}
	page.More = !page.Pending && page.NextByte < page.SizeBytes
	return nil
}

func (p *Page) consume(data []byte, omitted bool) {
	p.NextByte += int64(len(data))
	p.LinesScanned += bytes.Count(data, []byte{'\n'})
	if omitted {
		p.OmittedBytes += int64(len(data))
	}
}

func lineEnd(data []byte) int {
	return bytes.IndexByte(data, '\n') + 1
}

func lineText(line []byte) []byte {
	return bytes.TrimSuffix(bytes.TrimSuffix(line, []byte{'\n'}), []byte{'\r'})
}

type errorResult uint8

const (
	errorMissing errorResult = iota
	errorComplete
	errorPending
	errorOversized
)

func scriptErrorBlock(data []byte, firstEnd int, atEOF bool) (int, errorResult) {
	first, _ := errorBody(data[:firstEnd])
	if !expressionError(first) {
		return 0, errorMissing
	}
	var sawPosition, positionComplete bool
	for pos := firstEnd; ; {
		lineBytes := lineEnd(data[pos:])
		if lineBytes == 0 {
			if len(data) > maxRecordBytes {
				return pos, errorOversized
			}
			return 0, errorPending
		}
		end := pos + lineBytes
		body, timestamped := errorBody(data[pos:end])
		if expressionError(body) {
			return 0, errorMissing
		}
		if end > maxRecordBytes {
			return pos, errorOversized
		}
		switch {
		case bytes.HasPrefix(body, []byte("Error position: <")):
			sawPosition = true
			positionComplete = bytes.HasSuffix(body, []byte{'>'})
		case positionComplete:
			if bytes.HasPrefix(body, []byte("Error ")) || bytes.HasPrefix(body, []byte("Error:")) {
				return finishErrorBlock(data, end, atEOF)
			}
			return 0, errorMissing
		case timestamped:
			return 0, errorMissing
		case sawPosition:
			positionComplete = bytes.HasSuffix(body, []byte{'>'})
		}
		pos = end
	}
}

func finishErrorBlock(data []byte, end int, atEOF bool) (int, errorResult) {
	rest := data[end:]
	locationBytes := lineEnd(rest)
	if locationBytes == 0 {
		if len(data) < maxRecordBytes && ((!atEOF && len(rest) == 0) ||
			(len(rest) > 0 && couldStartFileLocation(rest))) {
			return 0, errorPending
		}
		return end, errorComplete
	}
	if end+locationBytes <= maxRecordBytes {
		body, _ := errorBody(rest[:locationBytes])
		if fileLocation(body) {
			end += locationBytes
		}
	}
	return end, errorComplete
}

func expressionError(body []byte) bool {
	return bytes.HasPrefix(body, []byte("Error in expression <")) ||
		bytes.HasPrefix(body, []byte("Error in expression:"))
}

func errorBody(line []byte) ([]byte, bool) {
	body := bytes.TrimSpace(lineText(line))
	if end := timestampPrefix.FindIndex(body); end != nil {
		return body[end[1]:], true
	}
	return body, false
}

func couldStartFileLocation(line []byte) bool {
	body, timestamped := errorBody(line)
	prefix := []byte("File ")
	return bytes.HasPrefix(prefix, body) || bytes.HasPrefix(body, prefix) ||
		(!timestamped && partialTimestamp.Match(body))
}

func fileLocation(body []byte) bool {
	const delimiter = ", line "
	index := bytes.LastIndex(body, []byte(delimiter))
	if index < 0 || !bytes.HasPrefix(body, []byte("File ")) {
		return false
	}
	lineNumber := body[index+len(delimiter):]
	return len(lineNumber) > 0 &&
		bytes.IndexFunc(lineNumber, func(r rune) bool { return r < '0' || r > '9' }) == -1
}

package gamelog

import (
	"bytes"
	"io"
	"regexp"
)

const (
	maxScanBytes   = 256 * 1024
	maxRecordBytes = 8 * 1024
	maxTextBytes   = 16 * 1024
)

var timestampPrefix = regexp.MustCompile(`^[0-9]{1,2}:[0-9]{2}:[0-9]{2}[ \t]+`)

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
				StartByte: page.NextByte, EndByte: page.NextByte + int64(end), Text: string(body),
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
	if !expressionError(errorBody(data[:firstEnd])) {
		return 0, errorMissing
	}
	var sawPosition bool
	for pos := firstEnd; ; {
		lineBytes := lineEnd(data[pos:])
		if lineBytes == 0 {
			if len(data) > maxRecordBytes {
				return maxRecordBytes, errorOversized
			}
			return 0, errorPending
		}
		end := pos + lineBytes
		if end > maxRecordBytes {
			return maxRecordBytes, errorOversized
		}
		body := errorBody(data[pos:end])
		switch {
		case expressionError(body):
			return 0, errorMissing
		case bytes.HasPrefix(body, []byte("Error position:")):
			sawPosition = true
		case sawPosition && (bytes.HasPrefix(body, []byte("Error ")) || bytes.HasPrefix(body, []byte("Error:"))):
			locationBytes := lineEnd(data[end:])
			if locationBytes == 0 && !atEOF && len(data) <= maxRecordBytes {
				return 0, errorPending
			}
			if locationBytes > 0 && end+locationBytes <= maxRecordBytes &&
				fileLocation(errorBody(data[end:end+locationBytes])) {
				end += locationBytes
			}
			return end, errorComplete
		}
		pos = end
	}
}

func expressionError(body []byte) bool {
	return bytes.HasPrefix(body, []byte("Error in expression <")) ||
		bytes.HasPrefix(body, []byte("Error in expression:"))
}

func errorBody(line []byte) []byte {
	body := bytes.TrimSpace(lineText(line))
	if match := timestampPrefix.FindIndex(body); match != nil {
		body = body[match[1]:]
	}
	return body
}

func fileLocation(body []byte) bool {
	_, lineNumber, ok := bytes.Cut(body, []byte(", line "))
	return bytes.HasPrefix(body, []byte("File ")) && ok &&
		len(lineNumber) > 0 && bytes.IndexFunc(lineNumber, func(r rune) bool { return r < '0' || r > '9' }) == -1
}

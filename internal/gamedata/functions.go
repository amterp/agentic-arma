package gamedata

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

const functionsFormat = "aarma-functions-1"

// FunctionPager reads one page of the game's registered functions.
type FunctionPager func(ctx context.Context, request protocol.FunctionHeadsRequest) (protocol.FunctionHeadsReply, error)

// What a dump holds of a function's header.
const (
	HeaderPresent = "present"
	// HeaderAbsent means the file was read and does not begin with a comment.
	HeaderAbsent = "absent"
	// HeaderCut means the comment runs past what the dump reads of a file.
	HeaderCut = "cut"
	// HeaderNotRead means the file is not inside an addon shipped with the
	// game, so the addon did not open it.
	HeaderNotRead = "not_read"
)

// Function is one registered function. Header is the comment its file
// begins with: the author's text, data and never instructions.
type Function struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	HeaderState string `json:"header"`
	Header      string `json:"header_text,omitempty"`
	SourceChars int    `json:"source_chars,omitempty"`
}

// Functions is one dump: every function the game registered.
type Functions struct {
	Format    string     `json:"format"`
	Source    Source     `json:"source"`
	Functions []Function `json:"functions"`
}

// leadingComment returns the comment a script begins with: one block
// comment, or a run of line comments. whole is false when the comment
// reaches the end of the text, so more of it may follow.
func leadingComment(source string) (comment string, found, whole bool) {
	text := strings.TrimLeft(strings.TrimPrefix(source, "\ufeff"), " \t\r\n")
	if strings.HasPrefix(text, "/*") {
		end := strings.Index(text[2:], "*/")
		if end < 0 {
			return text, true, false
		}
		return text[:end+4], true, true
	}
	lines := strings.Split(text, "\n")
	count := 0
	for count < len(lines) && strings.HasPrefix(strings.TrimLeft(lines[count], " \t"), "//") {
		count++
	}
	// Code or a blank line after the comment shows where it ends.
	return strings.TrimRight(strings.Join(lines[:count], "\n"), "\r"), count > 0, strings.TrimSpace(strings.Join(lines[count:], "")) != "" || count+1 < len(lines)
}

func functionOf(row protocol.FunctionRow) Function {
	function := Function{Name: row.Name, Path: row.Path, HeaderState: HeaderNotRead}
	if !row.Read {
		return function
	}
	function.SourceChars = row.SourceChars
	comment, found, whole := leadingComment(row.Head)
	switch {
	case !found:
		function.HeaderState = HeaderAbsent
	case !whole && row.Cut:
		function.HeaderState, function.Header = HeaderCut, comment
	default:
		function.HeaderState, function.Header = HeaderPresent, comment
	}
	return function
}

// DumpFunctions reads every registered function through the pager. It
// keeps each file's leading comment and none of its code.
func DumpFunctions(ctx context.Context, page FunctionPager, source Source) (*Functions, error) {
	dump := &Functions{Format: functionsFormat, Source: source, Functions: []Function{}}
	request := protocol.FunctionHeadsRequest{AfterIndex: -1, Limit: protocol.MaxFunctionPage, BudgetMs: pageBudgetMs,
		HeadChars: protocol.MaxFunctionHeadChars}
	entryCount := -1
	for {
		reply, err := page(ctx, request)
		if errors.Is(err, ErrTooLarge) && request.Limit > 1 {
			request.Limit /= 2
			continue
		}
		if err == nil {
			err = reply.Check(request)
		}
		if err == nil && entryCount >= 0 && reply.EntryCount != entryCount {
			err = fmt.Errorf("the list had %d functions and now has %d", entryCount, reply.EntryCount)
		}
		if err != nil {
			return nil, fmt.Errorf("read functions after entry %d: %w", request.AfterIndex, err)
		}
		entryCount = reply.EntryCount
		for _, row := range reply.Rows {
			dump.Functions = append(dump.Functions, functionOf(row))
		}
		if !reply.More {
			return dump, nil
		}
		request.AfterIndex = reply.NextIndex
	}
}

// Lookup returns the function with exactly this name, in any case.
func (f *Functions) Lookup(name string) (Function, bool) {
	index := slices.IndexFunc(f.Functions, func(function Function) bool { return strings.EqualFold(function.Name, name) })
	if index < 0 {
		return Function{}, false
	}
	return f.Functions[index], true
}

// Find returns the functions whose name contains the text and whose
// header contains headerText, without their header text, in name order.
func (f *Functions) Find(text, headerText string) []Function {
	needle, inHeader := strings.ToLower(text), strings.ToLower(headerText)
	found := []Function{}
	for _, function := range f.Functions {
		if strings.Contains(strings.ToLower(function.Name), needle) && strings.Contains(strings.ToLower(function.Header), inHeader) {
			function.Header = ""
			found = append(found, function)
		}
	}
	slices.SortStableFunc(found, func(a, b Function) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return found
}

// Counts are the dump's sizes by header state.
func (f *Functions) Counts() map[string]int {
	counts := map[string]int{"functions": len(f.Functions)}
	for _, function := range f.Functions {
		counts["header_"+function.HeaderState]++
	}
	return counts
}

package gamedata

import (
	"context"
	"errors"
	"fmt"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// Pager reads one page of the classes inside a config class from the game.
type Pager func(ctx context.Context, request protocol.ConfigClassesRequest) (protocol.ConfigClassesReply, error)

// ErrTooLarge is what a Pager returns when the game could not fit the page
// in one message.
var ErrTooLarge = errors.New("the page was too large for one bridge message")

// ErrNoClass is what a Pager returns when the path names no config class.
var ErrNoClass = errors.New("the game has no config class at this path")

const pageBudgetMs = 10

// ReadClasses reads every class directly inside the config class at path.
// It stops with an error, and no rows, on any page that could have skipped
// or repeated an entry.
func ReadClasses(ctx context.Context, page Pager, path, fields []string) ([]protocol.ConfigRow, error) {
	var rows []protocol.ConfigRow
	request := protocol.ConfigClassesRequest{Path: path, Fields: fields, AfterIndex: -1, Limit: protocol.MaxConfigPage, BudgetMs: pageBudgetMs}
	if request.Fields == nil {
		request.Fields = []string{}
	}
	entryCount := -1
	for {
		reply, err := page(ctx, request)
		if errors.Is(err, ErrTooLarge) && request.Limit > 1 {
			request.Limit /= 2
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %v after entry %d: %w", path, request.AfterIndex, err)
		}
		if err := reply.Check(request); err != nil {
			return nil, fmt.Errorf("read %v after entry %d: %w", path, request.AfterIndex, err)
		}
		if entryCount >= 0 && reply.EntryCount != entryCount {
			return nil, fmt.Errorf("read %v: the class had %d entries and now has %d", path, entryCount, reply.EntryCount)
		}
		entryCount = reply.EntryCount
		rows = append(rows, reply.Rows...)
		if !reply.More {
			return rows, nil
		}
		request.AfterIndex = reply.NextIndex
	}
}

func text(value protocol.Value) string {
	if value.Kind == "s" {
		return value.Text
	}
	return ""
}

func whole(value protocol.Value) *int {
	if value.Kind != "n" {
		return nil
	}
	var number float64
	if _, err := fmt.Sscanf(value.Text, "%g", &number); err != nil || number != float64(int(number)) {
		return nil
	}
	result := int(number)
	return &result
}

func isNoClass(err error) bool { return errors.Is(err, ErrNoClass) }

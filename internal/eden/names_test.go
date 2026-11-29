package eden

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/gamedata"
)

// configOf answers config reads from a table of path to rows, each row a
// class name followed by the values of the fields asked for.
func configOf(classes map[string][][]string) gamedata.Pager {
	return func(_ context.Context, request protocol.ConfigClassesRequest) (protocol.ConfigClassesReply, error) {
		rows, known := classes[strings.Join(request.Path, ">")]
		if !known {
			return protocol.ConfigClassesReply{}, fmt.Errorf("%w", gamedata.ErrNoClass)
		}
		reply := protocol.ConfigClassesReply{Rows: []protocol.ConfigRow{}, NextIndex: len(rows) - 1, EntryCount: len(rows)}
		for i, row := range rows {
			values := make([]protocol.Value, len(request.Fields))
			for field := range values {
				values[field] = protocol.Value{Kind: "nil"}
				if field+1 < len(row) && row[field+1] != "" {
					values[field] = protocol.Value{Kind: "s", Text: row[field+1]}
				}
			}
			reply.Rows = append(reply.Rows, protocol.ConfigRow{Index: i, ClassName: row[0], Values: values})
		}
		return reply, nil
	}
}

func TestAttributeNamesComeFromDataThenPropertyAndIncludeAModulesOwn(t *testing.T) {
	page := configOf(map[string][][]string{
		"Cfg3DEN>Logic>AttributeCategories":                         {{"Zed_Identity"}, {"Zed_Empty"}},
		"Cfg3DEN>Logic>AttributeCategories>Zed_Identity>Attributes": {{"Zed_A", "name", "ignored"}, {"Zed_B", "", "init"}, {"Zed_C", "NAME", ""}, {"Zed_D", "", ""}},
		"CfgVehicles>Zed_Module>Attributes":                         {{"Zed_E", "#zedRadius"}},
	})
	got, err := AttributeNames(context.Background(), page, "logic", "Zed_Module")
	want := []Name{{"name", "Zed_Identity"}, {"init", "Zed_Identity"}, {"#zedRadius", "Zed_Module"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v, want %v", got, err, want)
	}
	if got, err := AttributeNames(context.Background(), page, "marker", ""); err != nil || len(got) != 0 {
		t.Fatalf("a kind the config has no section for gave %v, %v", got, err)
	}
	if got, err := AttributeNames(context.Background(), page, "layer", ""); err != nil || got != nil {
		t.Fatalf("an unknown kind gave %v, %v", got, err)
	}
}

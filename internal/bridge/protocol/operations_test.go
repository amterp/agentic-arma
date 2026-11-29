package protocol_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// An addon built before the typed operations must still understand exec.
func TestExecRequestKeepsItsWireForm(t *testing.T) {
	request := protocol.ExecRequest{Action: protocol.Action{Header: protocol.NewHeader(protocol.Exec, "id-1"),
		Generation: protocol.Generation{Process: "game", Session: "3"}, RemainingMs: 900}, Script: "1"}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"version":"1","operation":"exec","id":"id-1","game_generation":"game","editor_generation":"3","remaining_ms":900,"script":"1"}`
	if string(body) != want {
		t.Fatalf("exec request is\n%s\nwant\n%s", body, want)
	}
}

func TestOperationsHaveDistinctNamesAndCapabilities(t *testing.T) {
	names, capabilities := map[string]bool{}, map[string]bool{}
	for _, op := range protocol.Operations {
		if names[op.Name] || capabilities[op.Capability] || len(op.Modes) == 0 {
			t.Fatalf("operation %q repeats a name or capability, or is allowed nowhere", op.Name)
		}
		names[op.Name], capabilities[op.Capability] = true, true
	}
}

func TestValueSurvivesTheWire(t *testing.T) {
	for _, text := range []string{`["s","a \"b\""]`, `["b",true]`, `["n","0.10000000149011611938"]`, `["nil"]`,
		`["other","OBJECT","B Alpha 1-1:1"]`, `["a",[["n","1.00000000000000000000"],["a",[]],["nil"]]]`} {
		var value protocol.Value
		if err := json.Unmarshal([]byte(text), &value); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		again, err := json.Marshal(value)
		if err != nil || string(again) != text {
			t.Fatalf("%s came back as %s (%v)", text, again, err)
		}
	}
	for _, text := range []string{`"plain"`, `[]`, `["n",1]`, `["s"]`, `["b","true"]`, `["a",null]`, `["what","x"]`, `["nil","extra"]`} {
		var value protocol.Value
		if err := json.Unmarshal([]byte(text), &value); err == nil {
			t.Fatalf("%s was accepted as a value", text)
		}
	}
}

func TestValuesCompareAsTheEngineHoldsThem(t *testing.T) {
	received := func(text string) protocol.Value {
		value, err := protocol.Received(json.RawMessage(text))
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		return value
	}
	if !received("0.1").Equal(protocol.Value{Kind: "n", Text: "0.10000000149011611938"}) {
		t.Fatal("0.1 does not equal the 32-bit float the engine renders for it")
	}
	if !received("16777217").Equal(received("16777216")) {
		t.Fatal("two numbers that are one 32-bit float compare as different")
	}
	if received("[1,\"a\"]").Equal(received("[1,\"b\"]")) || received("1").Equal(received("\"1\"")) || received("[1]").Equal(received("[1,1]")) {
		t.Fatal("different values compare as equal")
	}
	for _, text := range []string{"null", `{"a":1}`, `[1,null]`, ""} {
		if _, err := protocol.Received(json.RawMessage(text)); err == nil {
			t.Fatalf("%q was accepted as a value to send", text)
		}
	}
}

func TestDecodeReplyRefusesWhatWouldReadAsAZeroValue(t *testing.T) {
	const header = `"version":"1","operation":"eden_save","id":"a"`
	for name, c := range map[string]struct{ body, want string }{
		"complete":                 {`{` + header + `,"outcome":"completed","save_count_before":1,"save_count_after":2}`, ""},
		"a missing field":          {`{` + header + `,"outcome":"completed","save_count_before":1}`, `missing "save_count_after"`},
		"a null field":             {`{` + header + `,"outcome":"completed","save_count_before":1,"save_count_after":null}`, `missing "save_count_after"`},
		"an unknown field":         {`{` + header + `,"outcome":"completed","save_count_before":1,"save_count_after":2,"extra":1}`, "unknown field"},
		"rejected":                 {`{` + header + `,"outcome":"rejected","message":"no"}`, ""},
		"rejected with a result":   {`{` + header + `,"outcome":"rejected","message":"no","save_count_after":2}`, `carries "save_count_after"`},
		"rejected without reason":  {`{` + header + `,"outcome":"rejected"}`, "gives no reason"},
		"an outcome it never uses": {`{` + header + `,"outcome":"aborted","message":"x"}`, "unknown outcome"},
		"not an object":            {`[1]`, "must be a JSON object"},
	} {
		_, _, err := protocol.DecodeReply[protocol.EdenSaveReply]([]byte(c.body))
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got error %v, want one containing %q", name, err, c.want)
		}
	}
}

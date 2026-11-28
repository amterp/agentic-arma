package bridgetest

import "github.com/amterp/agentic-arma/internal/bridge/protocol"

// EngineAnswer is what the real game returned for the scripts the conformance
// cases send, as measured in the game suite. Any other script evaluates to
// itself as a string, which is what a quoted literal does.
func EngineAnswer(script string) Result {
	switch script {
	case "nil", "_undefinedThing + 1":
		return Result{Type: "nil"}
	case `1 + "a"`:
		return Result{Aborted: true, Errors: scriptErrors("Generic error in expression", "2")}
	case "[] select 5":
		return Result{Type: "nil", Errors: scriptErrors("0 elements provided, 6 expected", "3")}
	case "1 / 0":
		value := "inf"
		return Result{Type: "NaN", Value: &value, Errors: scriptErrors("Zero divisor", "2")}
	case `call compile "1 +"`:
		// The engine raises a compile error twice.
		return Result{Type: "nil", Errors: append(scriptErrors("Invalid number in expression", "3"),
			scriptErrors("Invalid number in expression", "3")...)}
	case `"ascii" + 1`:
		return Result{Aborted: true, Errors: scriptErrors("Generic error in expression", "8")}
	case `"日本語" + 1`:
		return Result{Aborted: true, Errors: scriptErrors("Generic error in expression", "12")}
	case `throw "boom"`:
		return Result{Aborted: true, Errors: scriptErrors(`Unhandled exception: "boom"`, "0")}
	case `_response = 19; _ticket = "client"; _response`:
		value := "19"
		return Result{Type: "SCALAR", Value: &value}
	case "1234567":
		return Result{Type: "SCALAR", Value: &script}
	}
	return Result{Type: "STRING", Value: &script}
}

func scriptErrors(message, positionBytes string) []protocol.ScriptError {
	return []protocol.ScriptError{{Message: message, File: "", Line: "1", PositionBytes: positionBytes}}
}

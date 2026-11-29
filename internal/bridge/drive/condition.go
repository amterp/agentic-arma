package drive

import (
	"fmt"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// Condition reads the reply to an SQF condition. It is usable only when the
// script completed, the addon positively reported no script errors, and the
// value is a boolean. Anything else returns a problem: an error list that is
// empty or unavailable, a nil and a non-boolean are none of them "false".
func Condition(reply protocol.ExecReply) (held bool, problem string) {
	switch {
	case reply.Outcome == protocol.Aborted:
		return false, fmt.Sprintf("a script error ended the condition before it returned (%d script errors reported)", len(reply.Errors))
	case reply.Outcome == protocol.ResultTooLarge:
		return false, "the condition returned a value too large to send, so not a boolean"
	case reply.Outcome != protocol.Completed:
		return false, fmt.Sprintf("the condition ended as %q", reply.Outcome)
	case reply.ScriptError == protocol.ErrorsObserved:
		return false, fmt.Sprintf("the condition raised %d script errors", max(len(reply.Errors), 1))
	case reply.ScriptError != protocol.NoErrorsObserved:
		return false, "the game could not say whether the condition raised script errors"
	case reply.SQFType == "nil":
		return false, "the condition returned nothing (nil). An undefined variable reads as nil without raising an error"
	case reply.SQFType != "BOOL" || reply.Value == nil || (*reply.Value != "true" && *reply.Value != "false"):
		return false, fmt.Sprintf("the condition returned a value of type %s, not a boolean", reply.SQFType)
	}
	return *reply.Value == "true", ""
}

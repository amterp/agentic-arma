package drive

import "github.com/amterp/agentic-arma/internal/bridge/protocol"

// ConditionKind says whether a reply can be read as a condition's answer.
type ConditionKind int

const (
	// ConditionUsable: the script completed, the addon positively reported
	// no script errors, and the value is a boolean.
	ConditionUsable ConditionKind = iota
	// ConditionScriptFailed: the script did not complete, raised an error,
	// or the addon could not say whether it raised one.
	ConditionScriptFailed
	// ConditionNil: an undefined variable reads as nil without an error,
	// so a nil is not "false".
	ConditionNil
	ConditionNotBoolean
)

// Condition reads the reply to an SQF condition. held means something only
// when the kind is ConditionUsable.
func Condition(reply protocol.ExecReply) (held bool, kind ConditionKind) {
	switch {
	case reply.Outcome != protocol.Completed || reply.ScriptError != protocol.NoErrorsObserved:
		return false, ConditionScriptFailed
	case reply.SQFType == "nil":
		return false, ConditionNil
	case reply.SQFType != "BOOL" || reply.Value == nil || (*reply.Value != "true" && *reply.Value != "false"):
		return false, ConditionNotBoolean
	}
	return *reply.Value == "true", ConditionUsable
}

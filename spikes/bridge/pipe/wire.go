package pipe

// Name is the spike's pipe. ProbeName is the control pipe for the
// remote-client test.
const (
	Name      = `\\.\pipe\aarma-spike`
	ProbeName = `\\.\pipe\aarma-spike-probe`
)

// Request is one line of JSON from the client.
type Request struct {
	// Via selects how the request reaches SQF: "cb" through the engine
	// callback, "poll" through the queue SQF drains each frame, or "ext" to
	// have the extension answer a command itself without SQF.
	Via       string `json:"via"`
	Body      string `json:"body"`
	TimeoutMs int    `json:"timeout_ms"`
}

// Response is one line of JSON back.
type Response struct {
	ID   string   `json:"id"`
	Text string   `json:"text"`
	Meta []string `json:"meta,omitempty"`
	Err  string   `json:"err,omitempty"`
	// CallbackRet is what the engine's callback returned for a "cb" request.
	CallbackRet *int    `json:"callback_ret,omitempty"`
	ElapsedMs   float64 `json:"elapsed_ms"`
}

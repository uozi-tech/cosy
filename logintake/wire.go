// Package logintake sends log records straight to a log-store
// intake (POST /intake/v1/logs) instead of through Aliyun SLS.
//
// The wire types mirror the receiver's contract field for field. They are
// defined here rather than imported so that cosy does not depend on the
// receiver's repository; the JSON names are the contract.
package logintake

// Path is the intake endpoint, appended to the configured base URL.
const Path = "/intake/v1/logs"

// Receiver limits. The receiver refuses a batch over MaxLines whole and
// answers 413 for a body over MaxWireBytes as sent or MaxBodyBytes inflated.
const (
	MaxWireBytes = 8 << 20
	MaxBodyBytes = 64 << 20
	MaxLines     = 5000
)

// Source is what every line of one batch shares. Instance names the sending
// process and stays with whatever it spools, so a resend after a restart is
// still recognized as the same lines.
type Source struct {
	Host     string      `json:"host"`
	Service  string      `json:"service"`
	Instance string      `json:"instance"`
	Version  string      `json:"version,omitempty"`
	Topic    string      `json:"topic,omitempty"`
	Tags     [][2]string `json:"tags,omitempty"`
}

// Line is one log record. Seq increases by one per line an instance sends to
// one store and never changes on resend: the receiver's dedupe key covers
// instance, seq, time and fields.
type Line struct {
	Seq          int64       `json:"seq"`
	TimeUnixNano int64       `json:"timeUnixNano"`
	Fields       [][2]string `json:"fields"`
}

// Batch is the request body.
type Batch struct {
	LogStoreID string `json:"logStoreId"`
	Source     Source `json:"source"`
	Lines      []Line `json:"lines"`
}

// Response answers an accepted batch.
type Response struct {
	Inserted int `json:"inserted"`
}

// ErrorBody is the body of every non-200 answer.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error codes the receiver answers with.
const (
	CodeInvalidBatch    = "invalid_batch"     // 400
	CodeTokenInvalid    = "token_invalid"     // 401
	CodeStoreNotGranted = "store_not_granted" // 403
	CodeTooLarge        = "too_large"         // 413
	CodeNotReady        = "intake_not_ready"  // 503
	CodeUnavailable     = "store_unavailable" // 503
)

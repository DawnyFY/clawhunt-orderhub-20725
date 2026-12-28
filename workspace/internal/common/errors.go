package common

const (
	CodeInvalidRequest      = "INVALID_REQUEST"
	CodeSKUNotFound         = "SKU_NOT_FOUND"
	CodeOrderNotFound       = "ORDER_NOT_FOUND"
	CodeReservationNotFound = "RESERVATION_NOT_FOUND"
	CodeInsufficientStock   = "INSUFFICIENT_STOCK"
	CodeIdempotencyConflict = "IDEMPOTENCY_KEY_CONFLICT"
	CodeOrderNotCancellable = "ORDER_NOT_CANCELLABLE"
	CodeNotImplemented      = "NOT_IMPLEMENTED"
	CodeUpstreamUnavailable = "UPSTREAM_UNAVAILABLE"
	CodeServiceUnavailable  = "SERVICE_UNAVAILABLE"
	CodeUpstreamTimeout     = "UPSTREAM_TIMEOUT"
	CodeInternalError       = "INTERNAL_ERROR"
)

type ErrorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

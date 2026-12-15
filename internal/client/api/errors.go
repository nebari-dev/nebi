package api

// ErrorResponse is the body of every error response of the client API:
//
//	{"error": {"code": "name_taken", "message": "project name is already taken", "details": {}}}
//
// Clients branch on Code, which is stable and part of the API contract,
// never on Message, which is for people and may change.
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody is the "error" object of an ErrorResponse.
type ErrorBody struct {
	// Code names the error, such as "name_taken". Stable.
	Code string `json:"code" example:"name_taken"`
	// Message describes the error for people.
	Message string `json:"message" example:"project name is already taken"`
	// Details carries extra data for the error, such as the IDs of the jobs
	// that keep a project busy. Always present; empty when there is none.
	Details map[string]any `json:"details"`
}

// Codes of the errors the API returns. Each resource adds the codes of the
// SDK errors its routes return.
const (
	CodeNotFound                = "not_found"
	CodeMethodNotAllowed        = "method_not_allowed"
	CodeUnauthorized            = "unauthorized"
	CodeForbiddenHost           = "forbidden_host"
	CodeForbiddenOrigin         = "forbidden_origin"
	CodeInternal                = "internal_error"
	CodeFolderPickerUnavailable = "folder_picker_unavailable"
	CodeWindowUnavailable       = "window_unavailable"
	// CodeSaveFileUnavailable: POST /desktop/save-file in a process that
	// has no native save dialog: nebi-web, where a download is a link.
	CodeSaveFileUnavailable = "save_file_unavailable"
	// CodeWindowNotReady: the desktop app has a window, but it is not open,
	// because it is still starting or has closed.
	CodeWindowNotReady = "window_not_ready"
	// CodeInvalidBody: the request body is not one JSON object of the
	// route's request type, or it has a field the type does not have.
	CodeInvalidBody = "invalid_body"
	// CodeBodyTooLarge: the request body is over the server's limit, 1 MiB.
	CodeBodyTooLarge = "body_too_large"
	// CodeInvalidParameter: a query parameter or header has a value the
	// route does not accept. Details name the parameter and the value.
	CodeInvalidParameter = "invalid_parameter"
)

package service

// StatusError 是「带 HTTP 语义的业务错误」：service 层决定 400/403/404，
// handler 层的 writeErr 只要 errors.As 出来就能直接映射，不再写一长串 switch。
// Msg 可以直接返回给前端（都是我们自己写的中文提示，不含敏感信息）。
type StatusError struct {
	Code int    // 想让 handler 返回的 HTTP 状态码
	Msg  string // 想让前端看到的 error 字段内容
}

func (e *StatusError) Error() string { return e.Msg }

func BadRequest(msg string) error { return &StatusError{Code: 400, Msg: msg} }
func NotFound(msg string) error   { return &StatusError{Code: 404, Msg: msg} }
func Forbidden(msg string) error  { return &StatusError{Code: 403, Msg: msg} }

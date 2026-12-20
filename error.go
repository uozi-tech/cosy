package cosy

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/settings"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type ErrorScope struct {
	scope string
}

func NewErrorScope(scope string) *ErrorScope {
	return &ErrorScope{scope}
}

// New create a new error with scope
func (s *ErrorScope) New(code int32, message string) error {
	return &Error{
		Scope:   s.scope,
		Code:    code,
		Message: message,
	}
}

// NewWithParams create a new error with scope and params
func (s *ErrorScope) NewWithParams(code int32, message string, params ...string) error {
	return &Error{
		Scope:   s.scope,
		Code:    code,
		Message: message,
		Params:  params,
	}
}

type Error struct {
	Scope   string   `json:"scope,omitempty"`
	Code    int32    `json:"code"`
	Message string   `json:"message"`
	Params  []string `json:"params,omitempty"`
	// HTTPStatus is the response status ErrHandler writes for this error; 0 (the default) keeps 500.
	// Set it with WithHTTPStatus. It is not part of the JSON body.
	HTTPStatus int `json:"-"`
}

func (e *Error) Error() string {
	if len(e.Params) == 0 {
		return e.Message
	}
	msg := e.Message
	for index, param := range e.Params {
		msg = strings.Replace(msg, fmt.Sprintf("{%d}", index), param, 1)
	}
	return msg
}

// NewError create a new error
func NewError(code int32, message string) error {
	return &Error{
		Code:    code,
		Message: message,
	}
}

// NewErrorWithParams create a new error with params
func NewErrorWithParams(code int32, message string, params ...string) error {
	return &Error{
		Code:    code,
		Message: message,
		Params:  params,
	}
}

// WrapErrorWithParams adds parameters to an existing error
func WrapErrorWithParams(err error, params ...string) error {
	if cErr, ok := errors.AsType[*Error](err); ok {
		newErr := *cErr
		newErr.Params = append(slices.Clone(cErr.Params), params...)
		return &newErr
	}
	return err
}

// WithHTTPStatus returns a copy of a cosy error that ErrHandler responds to with the given HTTP status instead of
// 500; the JSON body is unchanged. Declare it next to the error, e.g.
//
//	ErrArticleNotFound = cosy.WithHTTPStatus(e.New(4041, "Article not found"), http.StatusNotFound)
//
// A status outside 400-599 is ignored when responding (500 is used). Errors that are not a cosy error are
// returned unchanged.
func WithHTTPStatus(err error, status int) error {
	if cErr, ok := errors.AsType[*Error](err); ok {
		newErr := *cErr
		newErr.HTTPStatus = status
		return &newErr
	}
	return err
}

// httpStatus is the response status of a cosy error: its declared status when it is a 4xx/5xx, else 500.
func (e *Error) httpStatus() int {
	if e.HTTPStatus >= http.StatusBadRequest && e.HTTPStatus <= 599 {
		return e.HTTPStatus
	}
	return http.StatusInternalServerError
}

// errorResp error response
func errorResp(c *gin.Context, err error) {
	var cErr *Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, &Error{
			Code:    http.StatusNotFound,
			Message: gorm.ErrRecordNotFound.Error(),
		})
	case errors.As(err, &cErr):
		c.JSON(cErr.httpStatus(), cErr)
	default:
		if settings.ServerSettings.RunMode != gin.ReleaseMode {
			c.JSON(http.StatusInternalServerError, &Error{
				Code:    http.StatusInternalServerError,
				Message: err.Error(),
			})
			return
		}

		c.JSON(http.StatusInternalServerError, &Error{
			Code:    http.StatusInternalServerError,
			Message: "Server Error",
		})
	}
}

// errHandler error handler for internal use
func errHandler(c *gin.Context, err error) {
	s := logger.NewSessionLogger(c).WithOptions(zap.AddCallerSkip(2))
	s.Error(err)
	errorResp(c, err)
}

// ErrHandler error handler for external use
func ErrHandler(c *gin.Context, err error) {
	s := logger.NewSessionLogger(c).WithOptions(zap.AddCallerSkip(1))
	s.Error(err)
	errorResp(c, err)
}

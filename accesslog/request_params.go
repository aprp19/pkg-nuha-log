package accesslog

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/labstack/echo/v4"
)

const (
	cachedBodyKey  = "_accesslog_body"
	omittedBodyKey = "_accesslog_body_omitted"
)

func buildRequestParams(c echo.Context) map[string]interface{} {
	params := make(map[string]interface{})

	if query := queryParamsFromContext(c); len(query) > 0 {
		params["query"] = query
	}

	if pathParams := pathParamsFromContext(c); len(pathParams) > 0 {
		params["path_params"] = pathParams
	}

	if body, _ := c.Get(cachedBodyKey).([]byte); len(body) > 0 && json.Valid(body) {
		params["body"] = json.RawMessage(body)
	} else if omitted, _ := c.Get(omittedBodyKey).(bool); omitted {
		params["body"] = omittedBody(reasonOverCaptureLimit)
	}

	return params
}

func queryParamsFromContext(c echo.Context) map[string]interface{} {
	query := c.QueryParams()
	if len(query) == 0 {
		return nil
	}

	queryMap := make(map[string]interface{}, len(query))
	for key, values := range query {
		if len(values) == 1 {
			queryMap[key] = values[0]
		} else {
			queryMap[key] = values
		}
	}
	return queryMap
}

func pathParamsFromContext(c echo.Context) map[string]interface{} {
	names := c.ParamNames()
	if len(names) == 0 {
		return nil
	}

	pathParams := make(map[string]interface{}, len(names))
	for _, name := range names {
		if value := c.Param(name); value != "" {
			pathParams[name] = value
		}
	}
	if len(pathParams) == 0 {
		return nil
	}
	return pathParams
}

// replayBody serves the bytes already read, then the rest of the original body.
type replayBody struct {
	io.Reader
	io.Closer
}

type failedReader struct{ err error }

func (r failedReader) Read([]byte) (int, error) { return 0, r.err }

func cacheRequestBody(c echo.Context) {
	cacheRequestBodyLimit(c, defaultMaxCaptureBytes)
}

// cacheRequestBodyLimit reads at most limit bytes ahead of the handler. The
// handler still sees the whole body, including any read error.
func cacheRequestBodyLimit(c echo.Context, limit int) {
	req := c.Request()
	if req.Body == nil || req.Body == http.NoBody || req.ContentLength == 0 {
		return
	}
	if _, ok := c.Get(cachedBodyKey).([]byte); ok {
		return
	}

	original := req.Body
	data, err := io.ReadAll(io.LimitReader(original, int64(limit)+1))
	var rest io.Reader = original
	if err != nil {
		rest = failedReader{err: err}
	}
	req.Body = replayBody{Reader: io.MultiReader(bytes.NewReader(data), rest), Closer: original}

	switch {
	case err != nil:
	case len(data) > limit:
		c.Set(omittedBodyKey, true)
	default:
		c.Set(cachedBodyKey, data)
	}
}

func statusCodeFromContext(c echo.Context, err error) int {
	if err == nil {
		status := c.Response().Status
		if status == 0 {
			return http.StatusOK
		}
		return status
	}

	if he, ok := err.(*echo.HTTPError); ok {
		return he.Code
	}

	status := c.Response().Status
	if status >= 400 {
		return status
	}
	return http.StatusInternalServerError
}

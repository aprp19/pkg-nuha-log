package accesslog

import (
	"github.com/labstack/echo/v4"
	"reflect"
	"runtime"
	"strings"
	"sync"
)

func handlerName(h interface{}) string {
	v := reflect.ValueOf(h)
	if v.Kind() != reflect.Func {
		return ""
	}

	name := runtime.FuncForPC(v.Pointer()).Name()
	if idx := strings.LastIndex(name, "."); idx >= 0 {
		name = name[idx+1:]
	}
	return strings.TrimSuffix(name, "-fm")
}

// anonymousName reports names the compiler gives to closures ("func1",
// "func1.2", "glob..func3"), which say nothing about the handler.
func anonymousName(name string) bool {
	if name == "" {
		return true
	}
	name = strings.TrimPrefix(name, "glob..")
	if !strings.HasPrefix(name, "func") {
		return false
	}
	for _, r := range name[len("func"):] {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return len(name) > len("func")
}

// httpHandlerName names the handler of one request. Wrap sees a closure when it
// is registered as middleware (e.Use), so the route's own handler is read from
// the Echo context, and the route pattern is the last resort.
func httpHandlerName(wrapped string, c echo.Context) string {
	if !anonymousName(wrapped) {
		return wrapped
	}
	if name := routeHandlerName(c); !anonymousName(name) {
		return name
	}
	route := c.Path()
	if route == "" {
		route = c.Request().URL.Path
	}
	return c.Request().Method + " " + route
}

// routeNames caches handler names by "METHOD pattern". Echo registers the
// route's own function name, which survives its internal wrapping.
var routeNames sync.Map

func routeHandlerName(c echo.Context) string {
	e := c.Echo()
	if e == nil || c.Path() == "" {
		return ""
	}
	key := c.Request().Method + " " + c.Path()
	if cached, ok := routeNames.Load(key); ok {
		return cached.(string)
	}
	name := ""
	for _, r := range e.Routes() {
		if r.Method == c.Request().Method && r.Path == c.Path() {
			name = r.Name
			if idx := strings.LastIndex(name, "."); idx >= 0 {
				name = name[idx+1:]
			}
			name = strings.TrimSuffix(name, "-fm")
			break
		}
	}
	routeNames.Store(key, name)
	return name
}

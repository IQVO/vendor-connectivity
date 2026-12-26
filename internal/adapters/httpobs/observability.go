package httpobs

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/riandyrn/otelchi"
	otelchimetric "github.com/riandyrn/otelchi/metric"
)

// UseObservability installs the fleet's standard HTTP chain on r, in this
// order: RequestID, otelchi server span (named after the route pattern),
// request duration and active-request metrics, request log, panic recovery.
// /healthz and /readyz get no span, metric or log line. Call it before
// registering routes, after telemetry.Setup (otelchimetric binds the global
// MeterProvider at construction).
func UseObservability(r chi.Router, serviceName string, logger *slog.Logger) {
	metricCfg := otelchimetric.NewBaseConfig(serviceName)
	r.Use(
		middleware.RequestID,
		otelchi.Middleware(serviceName, otelchi.WithChiRoutes(r),
			otelchi.WithFilter(func(r *http.Request) bool { return !quietPaths[r.URL.Path] })),
		skipProbes(otelchimetric.NewServerRequestDuration(metricCfg)),
		skipProbes(otelchimetric.NewServerActiveRequests(metricCfg)),
		RequestLogger(logger),
		middleware.Recoverer,
	)
}

// skipProbes applies mw to every request except the probe paths.
func skipProbes(mw func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		wrapped := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if quietPaths[r.URL.Path] {
				next.ServeHTTP(w, r)
				return
			}
			wrapped.ServeHTTP(w, r)
		})
	}
}

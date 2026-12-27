// Package telemetry : traces OpenTelemetry (requêtes HTTP entrantes et appels sortants vers TMDB, indexeurs,
// qBittorrent). Désactivé par défaut : rien n'est envoyé tant que telemetry.otlp_endpoint est vide.
package telemetry

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// Setup active l'export OTLP/HTTP vers endpoint (ex. http://collecteur:4318). Renvoie la fonction d'arrêt (vide si
// désactivé) et un enrobage du gestionnaire HTTP.
func Setup(ctx context.Context, endpoint, version string) (shutdown func(context.Context) error, wrap func(http.Handler) http.Handler, err error) {
	if endpoint == "" {
		return func(context.Context) error { return nil }, func(h http.Handler) http.Handler { return h }, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, nil, err
	}
	opts := []otlptracehttp.Option{otlptracehttp.WithEndpoint(u.Host), otlptracehttp.WithTimeout(10 * time.Second)}
	if u.Scheme == "http" {
		opts = append(opts, otlptracehttp.WithInsecure())
	}
	exp, err := otlptracehttp.New(ctx, opts...)
	if err != nil {
		return nil, nil, err
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(resource.NewSchemaless(semconv.ServiceName("mediahub"), semconv.ServiceVersion(version))),
	)
	otel.SetTracerProvider(tp)
	// Les appels sortants (clients http sans transport explicite) deviennent des spans enfants.
	http.DefaultTransport = otelhttp.NewTransport(http.DefaultTransport)
	return tp.Shutdown, func(h http.Handler) http.Handler {
		return otelhttp.NewHandler(h, "mediahub", otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/healthz" && !strings.HasPrefix(r.URL.Path, "/static/")
		}))
	}, nil
}

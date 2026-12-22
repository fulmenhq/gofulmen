package signals_test

import (
	"context"
	"crypto/subtle"
	"log"
	"net/http"

	"github.com/fulmenhq/gofulmen/signals"
	"golang.org/x/time/rate"
)

func ExampleFulmenDefaultManager() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reloadFn := func(_ context.Context) error { return nil }
	shutdownFn := func(_ context.Context) error { return nil }

	mgr, err := signals.FulmenDefaultManager()
	if err != nil {
		log.Fatal(err)
	}

	// Register Unix config reload via Handle("hup", ...).
	// Unlike v0.3.x OnReload, reload keeps the manager running.
	_, _ = mgr.Handle("hup", func(_ string) {
		if err := reloadFn(context.Background()); err != nil {
			log.Printf("reload error: %v", err)
		}
	})

	// Register shutdown cleanup hooks (LIFO order; all hooks run).
	mgr.OnShutdown(func() {
		if err := shutdownFn(context.Background()); err != nil {
			log.Printf("shutdown error: %v", err)
		}
	})

	if _, err := mgr.Start(); err != nil {
		log.Fatal(err)
	}
	go func() {
		<-ctx.Done()
		mgr.Stop()
	}()
	mgr.Wait()
}

func ExampleNewAdminSignalEndpoint() {
	ep := signals.NewAdminSignalEndpoint(
		func(_ context.Context, signalID string) error {
			log.Printf("dispatch admin signal: %s", signalID)
			return nil
		},
		signals.AdminSignalEndpointConfig{
			AllowedSignals: []string{"HUP", "TERM"},
		},
	)

	// Wrap AdminSignalEndpoint with bearer auth and rate limiting before serving.
	const expectedHeader = "Bearer expected-token"
	limiter := rate.NewLimiter(rate.Limit(6.0/60.0), 3)
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !limiter.Allow() {
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(expectedHeader)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ep.ServeHTTP(w, r)
	})
	_ = protected
}

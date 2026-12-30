package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	application "github.com/mr-karan/doggo/internal/app"
	"github.com/mr-karan/doggo/pkg/models"
	"github.com/mr-karan/doggo/pkg/resolvers"
)

type httpResp struct {
	Status  string      `json:"status"`
	Message string      `json:"message,omitempty"`
	Data    interface{} `json:"data,omitempty"`
}

const systemNameserverErrorMessage = "Unable to load system DNS configuration."

type appContextKey struct{}

func handleIndexAPI(w http.ResponseWriter, r *http.Request) {
	var (
		app = r.Context().Value(appContextKey{}).(application.App)
	)

	sendResponse(w, http.StatusOK, fmt.Sprintf("Welcome to Doggo API. Version: %s", app.Version))
}

func handleHealthCheck(w http.ResponseWriter, r *http.Request) {
	sendResponse(w, http.StatusOK, "PONG")
}

func handleLookup(w http.ResponseWriter, r *http.Request) {
	var (
		app = r.Context().Value(appContextKey{}).(application.App)
	)

	// Read body.
	b, err := io.ReadAll(r.Body)
	if err != nil {
		app.Logger.Error("error reading request body", "error", err)
		sendErrorResponse(w, "Invalid JSON payload", http.StatusBadRequest, nil)
		return
	}
	// Prepare query flags.
	qFlags := models.QueryFlags{RD: true}
	if err := json.Unmarshal(b, &qFlags); err != nil {
		app.Logger.Error("error unmarshalling payload", "error", err)
		sendErrorResponse(w, "Invalid JSON payload", http.StatusBadRequest, nil)
		return
	}

	app.QueryFlags = qFlags
	// Load fallbacks.
	app.LoadFallbacks()

	// Load Questions.
	if err := app.PrepareQuestions(); err != nil {
		app.Logger.Error("error preparing DNS questions", "error", err)
		sendErrorResponse(w, err.Error(), http.StatusBadRequest, nil)
		return
	}

	if len(app.Questions) == 0 {
		sendErrorResponse(w, "Missing field `query`.", http.StatusBadRequest, nil)
		return
	}

	if ecs := app.QueryFlags.ECS; ecs != "" {
		if _, err := resolvers.ParseECS(ecs); err != nil {
			app.Logger.Error("error validating ecs", "error", err)
			sendErrorResponse(w, fmt.Sprintf("invalid ecs: %v", err), http.StatusBadRequest, nil)
			return
		}
	}

	// Load Nameservers.
	if err := app.LoadNameservers(); err != nil {
		app.Logger.Error("error loading nameservers", "error", err)
		sendNameserverLoadError(w, err)
		return
	}

	app.Logger.Debug("Loaded nameservers", "nameservers", app.Nameservers)

	// Load Resolvers.
	rslvrs, err := resolvers.LoadResolvers(resolvers.Options{
		Nameservers:        app.Nameservers,
		UseIPv4:            app.QueryFlags.UseIPv4,
		UseIPv6:            app.QueryFlags.UseIPv6,
		UseHTTP3:           app.QueryFlags.UseHTTP3,
		SearchList:         app.ResolverOpts.SearchList,
		Ndots:              app.ResolverOpts.Ndots,
		Timeout:            app.QueryFlags.Timeout * time.Second,
		Logger:             app.Logger,
		InsecureSkipVerify: app.QueryFlags.InsecureSkipVerify,
		TLSHostname:        app.QueryFlags.TLSHostname,
		SourceAddr:         app.QueryFlags.SourceAddr,
	})
	if err != nil {
		app.Logger.Error("error loading resolver", "error", err)
		sendErrorResponse(w, err.Error(), http.StatusBadRequest, nil)
		return
	}
	app.Resolvers = rslvrs

	app.Logger.Debug("Loaded resolvers", "resolvers", app.Resolvers)

	// Build query flags from the request payload
	queryFlags := resolvers.QueryFlags{
		AA: app.QueryFlags.AA,
		AD: app.QueryFlags.AD,
		CD: app.QueryFlags.CD,
		RD: app.QueryFlags.RD,
		Z:  app.QueryFlags.Z,
		DO: app.QueryFlags.DO,

		// EDNS0 options
		NSID:    app.QueryFlags.NSID,
		Cookie:  app.QueryFlags.Cookie,
		Padding: app.QueryFlags.Padding,
		EDE:     app.QueryFlags.EDE,
		ECS:     app.QueryFlags.ECS,
		Bufsize: app.QueryFlags.Bufsize,
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	defer func() {
		if err := resolvers.CloseResolvers(app.Resolvers); err != nil {
			app.Logger.Debug("error closing resolvers", "error", err)
		}
	}()

	var (
		wg           sync.WaitGroup
		mu           sync.Mutex
		allResponses []resolvers.Response
		allErrors    []error
	)

	for _, resolver := range app.Resolvers {
		wg.Add(1)
		go func(r resolvers.Resolver) {
			defer wg.Done()
			responses, err := r.Lookup(ctx, app.Questions, queryFlags)
			mu.Lock()
			defer mu.Unlock()
			// Collect any responses the resolver produced even when err != nil
			// so partial successes (some questions answered, some failed) and
			// multi-resolver fan-outs where one resolver is unreachable do not
			// drop the responses we already have.
			allResponses = append(allResponses, responses...)
			if err != nil {
				allErrors = append(allErrors, &resolvers.LookupError{
					Nameserver: r.Address(),
					Err:        err,
				})
			}
		}(resolver)
	}

	wg.Wait()

	if len(allResponses) == 0 {
		if len(allErrors) > 0 {
			app.Logger.Error("errors looking up DNS records", "errors", allErrors)
			sendErrorResponse(w, "Error looking up for records.", http.StatusInternalServerError, nil)
			return
		}
		sendErrorResponse(w, "No records found.", http.StatusNotFound, nil)
		return
	}

	if len(allErrors) > 0 {
		app.Logger.Warn("partial lookup failure", "errors", allErrors)
	}

	sendResponse(w, http.StatusOK, allResponses)
}

func sendNameserverLoadError(w http.ResponseWriter, err error) {
	if errors.Is(err, application.ErrSystemNameservers) {
		sendErrorResponse(w, systemNameserverErrorMessage, http.StatusInternalServerError, nil)
		return
	}
	sendErrorResponse(w, err.Error(), http.StatusBadRequest, nil)
}

// wrap is a middleware that wraps HTTP handlers and injects the "app" context.
func wrap(app application.App, next http.HandlerFunc) http.HandlerFunc {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), appContextKey{}, app)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// sendResponse sends a JSON envelope to the HTTP response.
func sendResponse(w http.ResponseWriter, code int, data interface{}) {
	out, err := json.Marshal(httpResp{Status: "success", Data: data})
	if err != nil {
		sendErrorResponse(w, "Internal Server Error", http.StatusInternalServerError, nil)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if _, err := w.Write(out); err != nil {
		slog.Debug("error writing response", "error", err)
	}
}

// sendErrorResponse sends a JSON error envelope to the HTTP response.
func sendErrorResponse(w http.ResponseWriter, message string, code int, data interface{}) {
	resp := httpResp{Status: "error",
		Message: message,
		Data:    data}
	out, err := json.Marshal(resp)
	if err != nil {
		slog.Error("error encoding error response", "error", err)
		code = http.StatusInternalServerError
		out = []byte(`{"status":"error","message":"Internal Server Error"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if _, err := w.Write(out); err != nil {
		slog.Debug("error writing error response", "error", err)
	}
}

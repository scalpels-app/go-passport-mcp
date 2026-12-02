// Package mcp serves Laravel-style MCP servers from a Laravel Go application,
// on the official Go SDK (github.com/modelcontextprotocol/go-sdk).
//
// A Server lists its Tools, and a route file mounts it with route.Handle, like
// Mcp::web in routes/ai.php. Tools receive a Request that is the HTTP
// request's context, so they can query models and read the user that the
// route's middleware authenticated, such as with auth.User.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/config"
)

// Server is an MCP server and the tools it offers, like a Server class in
// Laravel MCP.
type Server struct {
	name         string
	version      string
	instructions string
	tools        []*Tool
}

// NewServer returns a server with no tools.
func NewServer(name, version string) *Server {
	return &Server{name: name, version: version}
}

// Instructions tells clients how to use the server.
func (s *Server) Instructions(text string) *Server {
	s.instructions = text

	return s
}

// Tool adds tools, which clients see in this order.
func (s *Server) Tool(tools ...*Tool) *Server {
	s.tools = append(s.tools, tools...)

	return s
}

// Handler serves the server over Streamable HTTP. Mount it with
// route.Handle and authenticate it with the route's middleware.
//
// It's stateless: each POST carries one message and gets its answer in the
// same response, which suits scale-to-zero hosting and a request per context.
// A call answers with JSON, unless the client sent a progressToken, in which
// case the answer is a text/event-stream that carries the progress first.
func (s *Server) Handler() http.Handler {
	build := func(hr *http.Request) *sdk.Server { return s.build(hr) }
	// The SDK refuses every non-localhost Host on a loopback connection, which
	// is how a platform's proxy reaches the app, so allowedHost replaces it...
	plain := sdk.NewStreamableHTTPHandler(build, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true, DisableLocalhostProtection: true})
	streaming := sdk.NewStreamableHTTPHandler(build, &sdk.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true})

	return http.HandlerFunc(func(w http.ResponseWriter, hr *http.Request) {
		if !allowedHost(hr) {
			http.Error(w, "Forbidden: invalid Host header", http.StatusForbidden)

			return
		}

		if hr.Method != http.MethodPost {
			plain.ServeHTTP(w, hr)

			return
		}

		body, err := io.ReadAll(io.LimitReader(hr.Body, sdk.DefaultMaxRequestBodyBytes+1))
		if err != nil {
			http.Error(w, "Couldn't read the request.", http.StatusBadRequest)

			return
		}
		hr.Body = io.NopCloser(bytes.NewReader(body))

		if wantsProgress(body) {
			streaming.ServeHTTP(w, hr)

			return
		}
		plain.ServeHTTP(w, hr)
	})
}

// build makes the server for one HTTP request, with only the tools that
// request may see, like shouldRegister in Laravel MCP.
func (s *Server) build(hr *http.Request) *sdk.Server {
	server := sdk.NewServer(
		&sdk.Implementation{Name: s.name, Version: s.version},
		&sdk.ServerOptions{Instructions: s.instructions},
	)

	request := &Request{Context: hr.Context(), HTTP: hr}
	for _, tool := range s.tools {
		if tool.visible == nil || tool.visible(request) {
			tool.add(server, hr)
		}
	}

	return server
}

// allowedHost guards against DNS rebinding: requests must name the app's own
// host from APP_URL, or a loopback host.
func allowedHost(hr *http.Request) bool {
	host := hr.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if slices.Contains([]string{"localhost", "127.0.0.1", "::1", "[::1]"}, host) {
		return true
	}

	app, err := url.Parse(config.From(hr.Context()).App.URL)

	return err == nil && strings.EqualFold(host, app.Hostname())
}

// wantsProgress reports whether a JSON-RPC message asks for progress updates.
func wantsProgress(body []byte) bool {
	var message struct {
		Params struct {
			Meta struct {
				ProgressToken any `json:"progressToken"`
			} `json:"_meta"`
		} `json:"params"`
	}

	return json.Unmarshal(body, &message) == nil && message.Params.Meta.ProgressToken != nil
}

// Request is the HTTP request that carried an MCP message, as a tool sees it.
// It's the request's context, so pass it to models, queries, and auth.User.
type Request struct {
	context.Context

	// HTTP is the request that carried the message.
	HTTP *http.Request

	// call is the SDK's context for the message, which routes notifications
	// to the stream that answers it.
	call          context.Context
	session       *sdk.ServerSession
	progressToken any
}

// Progress streams a progress update to the client while the tool runs.
// Clients that didn't ask for progress don't get any, as the spec requires.
func (r *Request) Progress(done, total int, message string) {
	if r.progressToken == nil || r.session == nil {
		return
	}

	// A client that went away can't see progress anyway, so a failed send
	// isn't the tool's error...
	_ = r.session.NotifyProgress(r.call, &sdk.ProgressNotificationParams{
		ProgressToken: r.progressToken,
		Progress:      float64(done),
		Total:         float64(total),
		Message:       message,
	})
}

// Response is what a tool returns to the client.
type Response struct {
	result *sdk.CallToolResult
}

// Text answers with text.
func Text(text string) *Response {
	return &Response{&sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}}
}

// JSON answers with structured content, which clients also receive as text.
func JSON(value any) (*Response, error) {
	text, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}

	return &Response{&sdk.CallToolResult{
		Content:           []sdk.Content{&sdk.TextContent{Text: string(text)}},
		StructuredContent: value,
	}}, nil
}

// Error answers with a failure the model can read and recover from, such as
// an unknown record.
func Error(message string) *Response {
	return &Response{&sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: message}}, IsError: true}}
}

// Tool is a tool an MCP client may call, like a Tool class in Laravel MCP.
type Tool struct {
	name     string
	readOnly bool
	visible  func(r *Request) bool
	add      func(server *sdk.Server, hr *http.Request)
}

// NewTool defines a tool. Its input schema, which clients see, comes from In:
// field names from json tags, descriptions from jsonschema tags. The SDK
// validates the client's arguments against it before handle runs.
func NewTool[In any](name, description string, handle func(r *Request, input In) (*Response, error)) *Tool {
	tool := &Tool{name: name}
	tool.add = func(server *sdk.Server, hr *http.Request) {
		definition := &sdk.Tool{Name: name, Description: description}
		if tool.readOnly {
			definition.Annotations = &sdk.ToolAnnotations{ReadOnlyHint: true}
		}

		sdk.AddTool(server, definition, func(ctx context.Context, call *sdk.CallToolRequest, input In) (*sdk.CallToolResult, any, error) {
			// The HTTP request's context carries the application and the user
			// the route authenticated; the SDK's context only carries the session...
			request := &Request{Context: hr.Context(), HTTP: hr, call: ctx, session: call.Session, progressToken: call.Params.GetProgressToken()}

			response, err := handle(request, input)
			if err != nil {
				// A tool's own failure is a result the model can read, not a
				// protocol error...
				return Error(err.Error()).result, nil, nil
			}

			return response.result, nil, nil
		})
	}

	return tool
}

// ReadOnly marks the tool as one that doesn't change anything.
func (t *Tool) ReadOnly() *Tool {
	t.readOnly = true

	return t
}

// When shows the tool only to requests for which visible returns true, like
// shouldRegister in Laravel MCP. Hidden tools can't be called either.
func (t *Tool) When(visible func(r *Request) bool) *Tool {
	t.visible = visible

	return t
}

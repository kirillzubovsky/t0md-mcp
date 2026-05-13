// Standalone MCP server for t0md — exposes pdf-to-markdown conversion as a
// tool that Claude Code and other MCP-compatible agents can call locally
// over stdio. Forwards requests to a t0md HTTP instance.
//
// Protocol: JSON-RPC 2.0 over stdio (newline-delimited messages)
// Spec: https://modelcontextprotocol.io
package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	serverName      = "t0md"
	serverVersion   = "1.0.0"
	protocolVersion = "2024-11-05"
)

// baseURL is the t0md instance to call. Override with T0MD_URL env var
// to point at a local dev server (e.g. http://localhost:8080).
func baseURL() string {
	if u := os.Getenv("T0MD_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return "https://t0md.com"
}

// ── JSON-RPC types ────────────────────────────────────────────────────────────

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string  `json:"jsonrpc"`
	ID      any     `json:"id"`
	Result  any     `json:"result,omitempty"`
	Error   *rpcErr `json:"error,omitempty"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func send(v any) {
	b, _ := json.Marshal(v)
	fmt.Fprintf(os.Stdout, "%s\n", b)
}

func ok(id any, result any) {
	send(rpcResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func fail(id any, code int, msg string) {
	send(rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcErr{Code: code, Message: msg}})
}

func textContent(text string) any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
}

// ── Tool definitions ──────────────────────────────────────────────────────────

var tools = []map[string]any{
	{
		"name":        "convert_pdf_to_markdown",
		"description": "Convert a PDF on disk to clean Markdown using t0md.com. Pass either a local file path OR base64-encoded bytes. The Markdown is saved to disk and the path is returned.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pdf_path": map[string]any{
					"type":        "string",
					"description": "Absolute path to a PDF file on disk to convert.",
				},
				"pdf_base64": map[string]any{
					"type":        "string",
					"description": "Alternative to pdf_path: the PDF bytes encoded as base64.",
				},
				"output_path": map[string]any{
					"type":        "string",
					"description": "Optional. Where to save the resulting .md file. If omitted, a path next to the source (or in TempDir for base64 input) is chosen.",
				},
			},
		},
	},
}

// ── Tool handlers ─────────────────────────────────────────────────────────────

func handleConvertPDFToMarkdown(id any, rawArgs json.RawMessage) {
	var args struct {
		PDFPath    string `json:"pdf_path"`
		PDFBase64  string `json:"pdf_base64"`
		OutputPath string `json:"output_path"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		fail(id, -32602, "invalid arguments")
		return
	}

	var pdfBytes []byte
	var sourceName string

	switch {
	case args.PDFPath != "":
		b, err := os.ReadFile(args.PDFPath)
		if err != nil {
			fail(id, -32602, "could not read pdf_path: "+err.Error())
			return
		}
		pdfBytes = b
		sourceName = filepath.Base(args.PDFPath)

	case args.PDFBase64 != "":
		b, err := base64.StdEncoding.DecodeString(args.PDFBase64)
		if err != nil {
			fail(id, -32602, "pdf_base64 is not valid base64: "+err.Error())
			return
		}
		pdfBytes = b
		sourceName = "document.pdf"

	default:
		fail(id, -32602, "either pdf_path or pdf_base64 is required")
		return
	}

	// Build multipart upload to t0md /convert
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", sourceName)
	if err != nil {
		fail(id, -32603, "build upload: "+err.Error())
		return
	}
	if _, err := part.Write(pdfBytes); err != nil {
		fail(id, -32603, "build upload: "+err.Error())
		return
	}
	mw.Close()

	resp, err := http.Post(baseURL()+"/convert", mw.FormDataContentType(), &body)
	if err != nil {
		fail(id, -32603, "t0md request failed: "+err.Error())
		return
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		fail(id, -32603, fmt.Sprintf("t0md returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody))))
		return
	}

	var result struct {
		Markdown string `json:"markdown"`
		Filename string `json:"filename"`
		Pages    int    `json:"pages"`
		Bytes    int    `json:"bytes"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		fail(id, -32603, "failed to parse response: "+err.Error())
		return
	}

	outPath := args.OutputPath
	if outPath == "" {
		base := strings.TrimSuffix(sourceName, filepath.Ext(sourceName))
		if base == "" {
			base = "document"
		}
		if args.PDFPath != "" {
			outPath = filepath.Join(filepath.Dir(args.PDFPath), base+".md")
		} else {
			outPath = filepath.Join(os.TempDir(), fmt.Sprintf("t0md-%d-%s.md", time.Now().UnixMilli(), base))
		}
	}
	if !strings.HasSuffix(strings.ToLower(outPath), ".md") {
		outPath += ".md"
	}

	if err := os.WriteFile(outPath, []byte(result.Markdown), 0644); err != nil {
		fail(id, -32603, "failed to write file: "+err.Error())
		return
	}

	ok(id, textContent(fmt.Sprintf(
		"Converted PDF (%d pages, %d bytes) to Markdown.\nSaved to: %s\nMarkdown size: %d chars\n",
		result.Pages, result.Bytes, outPath, len(result.Markdown),
	)))
}

// ── Main loop ─────────────────────────────────────────────────────────────────

func main() {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024*1024), 64*1024*1024) // 64 MB max — base64 PDFs can be large

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			fail(nil, -32700, "parse error")
			continue
		}

		switch req.Method {

		case "initialize":
			ok(req.ID, map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": serverName, "version": serverVersion},
			})

		case "notifications/initialized":
			// notification — no response

		case "tools/list":
			ok(req.ID, map[string]any{"tools": tools})

		case "tools/call":
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(req.Params, &p); err != nil {
				fail(req.ID, -32602, "invalid params")
				continue
			}
			switch p.Name {
			case "convert_pdf_to_markdown":
				handleConvertPDFToMarkdown(req.ID, p.Arguments)
			default:
				fail(req.ID, -32602, "unknown tool: "+p.Name)
			}

		default:
			fail(req.ID, -32601, "method not found: "+req.Method)
		}
	}
}

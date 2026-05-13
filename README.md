# t0md-mcp

Stdio MCP adapter for [t0md.com](https://t0md.com) — converts PDFs to clean Markdown via the Model Context Protocol.

## What this is

A tiny standalone Go binary that speaks stdio MCP (JSON-RPC 2.0 over stdin/stdout) and forwards conversion requests to a t0md HTTP server. Use it when your MCP client only supports stdio (e.g. Claude Desktop on the free tier).

If your client supports streamable-HTTP MCP — Claude Code, Cursor, VS Code, Continue.dev — you don't need this binary. Point your client straight at `https://t0md.com/mcp` instead.

## Requirements

- Go 1.23+ to build
- Network access to `https://t0md.com` at runtime (or a self-hosted t0md instance — see `T0MD_URL` below)

## Install

```bash
git clone https://github.com/kirillzubovsky/t0md-mcp.git
cd t0md-mcp
go build -o /usr/local/bin/t0md-mcp .
```

## Configure your client

Point your stdio MCP client at the installed binary. For example, Claude Desktop's `claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "t0md": {
      "command": "/usr/local/bin/t0md-mcp"
    }
  }
}
```

## Environment variables

- `T0MD_URL` — override the t0md server URL. Defaults to `https://t0md.com`. Set to e.g. `http://localhost:8080` to point at a local t0md dev server.

## Tools exposed

- `convert_pdf_to_markdown` — takes a `pdf_path` (absolute) or `pdf_base64`, returns Markdown saved to disk.

## Related

- Main project: [github.com/kirillzubovsky/t0md](https://github.com/kirillzubovsky/t0md)
- Hosted service & docs: [t0md.com/mcp](https://t0md.com/mcp)

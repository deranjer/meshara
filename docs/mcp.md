# Connect an AI client to Meshara

Meshara uses the same OAuth connection flow as Cookira. Add the URL ending in `/mcp` to your client and sign in to Meshara when prompted. Approve **Read-only** or, for an administrator account, **Read and write**. Manage and revoke connections under **Settings → Connected apps**.

## Local access

Compose enables MCP on the configured localhost port. For example, if Meshara runs on port 8095:

```powershell
codex mcp add meshara --url http://127.0.0.1:8095/mcp
codex mcp login meshara
```

```powershell
claude mcp add --transport http meshara http://127.0.0.1:8095/mcp
```

Run `/mcp` in Claude Code to complete sign-in.

## Hosted clients

For hosted clients such as ChatGPT, configure Meshara behind an HTTPS reverse proxy and set `MESHARA_PUBLIC_URL` to its external origin, for example `https://meshara.example.com`. Preserve the request host and set `X-Forwarded-Proto` to `https` at the proxy. Add `https://meshara.example.com/mcp` as an OAuth MCP server, with client ID and secret left empty for dynamic registration. When running the Go binary directly, set `MESHARA_PUBLIC_URL` to enable MCP.

## Permissions

Read-only connections can browse and search the catalog, read print history, preview models and instructions, and download projects, files, and saved revisions. Read/write connections use Meshara’s administrator permissions for library creation and scans, imports, project edits, file management, version history, trash, print logs, and viewer account management.

Project deletion, library deletion, administrator creation, and approval of connected apps require a human session. Credentials issued to MCP clients work only at `/mcp`.

For uploads, pass the filename and standard base64 bytes to `review_import` or `replace_file`. Each tool call accepts up to 48 MiB of decoded files. Use `commit_import` with the token returned by `review_import` to create a project or add to an existing one. File and project download tools return bytes in `structuredContent.data`, with byte ranges for reading in chunks. Use the Meshara web interface for larger uploads or previews that exceed the MCP response limit.

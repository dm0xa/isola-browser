# isola documentation

isola is a self-hosted, throwaway browser sandbox. Each session runs in its own locked-down Docker container and streams the page to your browser. When the session ends, the container is deleted, so no cookies, history or other state carry over.

These docs cover running, configuring and integrating isola. For an overview and a quick start, see the repository [README](../README.md).

## Start here

| I want to… | Read |
| :--- | :--- |
| Run isola for the first time | [Getting started](getting-started.md) |
| Change ports, session limits, DNS, or the warm pool | [Configuration](configuration.md) |
| Understand how the pieces fit together | [Architecture](architecture.md) |
| See which binaries exist and how they are built | [Binaries](binaries.md) |
| Understand how video and audio are streamed | [Transport](transport.md) |
| Know why a keyframe request or quality change restarts the encoder | [Encoder runtime control](encoder-runtime-control.md) |
| Read the traffic log, run recon, and hand off evidence | [Traffic analysis](analysis.md) |
| Drive isola from my own code | [API reference](api.md) |
| Automate with an AI agent (MCP) or a custom client | [Automation](automation.md) |
| Drive isola over MCP with exact tool arguments | [MCP usage guide](skills/isola-mcp-usage/SKILL.md) |
| Understand the isolation model | [Security](security.md) |
| Know which outside services recon can contact | [Third parties](third-parties.md) |
| Lock down API/MCP on a public host | [Security → API and MCP authentication](security.md#api-and-mcp-authentication) |
| Run it in production | [Deployment](deployment.md) |
| Choose a release version and cut it | [Versioning](versioning.md) |
| Diagnose a problem | [Troubleshooting](troubleshooting.md) |
| Diagnose a session that fails to start | [Deployment → Troubleshooting: sessions fail to start](deployment.md#troubleshooting-sessions-fail-to-start) |

## At a glance

- **One process, one port.** A single Go binary serves the React UI, the REST API, the WebSocket relay and, optionally, an MCP endpoint, all on one port (default `8080`).
- **One container per session.** Deleted after use, with a read-only root filesystem, dropped capabilities and ports published on loopback only.
- **One way to stream.** H.264 (Annex-B) over WebSocket, decoded in the browser with WebCodecs. No VNC and no WebRTC.
- **Automation.** `GET /api/sessions/{id}/network` returns the network log over REST. Optional MCP adds snapshots, screenshots, the network log, request-graph images and input. Custom clients can also send JSON input over the session WebSocket.

## License

isola is released under the MIT license. See the repository [LICENSE](../LICENSE).

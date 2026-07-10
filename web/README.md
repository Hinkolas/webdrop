# webdrop web

The SvelteKit (Svelte 5 + Tailwind 4) frontend for [webdrop](../README.md), built with `adapter-node` and served as its own container.

```sh
bun install
bun run dev      # UI on :5173; /api is proxied to the Go server on :8080
bun run check    # svelte-check
bun run lint     # prettier + eslint
bun run build    # production build into build/
```

Runtime environment: `PORT` (default 3000), `ORIGIN` (public origin when behind a proxy), `PUBLIC_API_URL` (only for split-origin deployments; empty means same-origin `/api`).

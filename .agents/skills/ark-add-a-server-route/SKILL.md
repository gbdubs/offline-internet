---
name: ark-add-a-server-route
description: Add or change an HTTP API route in Ark's Go server.
---

# Add a server route

1. Add the handler to the best file in `internal/server/`:

   ```go
   func (s *Server) apiThing(w http.ResponseWriter, r *http.Request) (any, error) {
   	return map[string]any{"ok": true}, nil
   }
   ```

2. Register it with the others in `Handler()` in `server.go`:
   `api("GET /api/thing", s.apiThing)`.
3. Read a JSON body with `decode(r, &req)`. Return an `error` for bad input.
4. Requests that change anything are POST. Phones can only read, unless a path is
   listed in `remoteAllowedPost`.
5. Add a test beside the code. `newTestServer(t)` in `server_test.go` gives a handler.
6. Run `sh scripts/check.sh`.

# Game Server tests

Tests are split by scope:

- `unit/` tests GameInstance completion transitions, missing room association, manager retry behavior, cleanup ordering and concurrent notification deduplication, in addition to the existing lifecycle and manager APIs.
- `integration/` tests Main Server shutdown and completion notification wiring through the Gateway bidirectional stream.

Run each scope or the complete suite from `game/`:

```sh
go test ./test/unit/...
go test ./test/integration/...
go test ./...
go test -race ./...
```

The tests live outside production packages, so include the code under test explicitly when measuring statement coverage. Unit coverage and Main Server integration coverage can be measured separately:

```sh
go test -coverpkg=./internal/instance \
  -coverprofile=/tmp/game-unit-coverage.out ./test/unit/...
go tool cover -func=/tmp/game-unit-coverage.out

go test -coverpkg=./internal/server,./internal/transport/grpc \
  -coverprofile=/tmp/game-integration-coverage.out ./test/integration/...
go tool cover -func=/tmp/game-integration-coverage.out
```

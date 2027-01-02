# Testing offline

Run from a RadGo checkout with a suitable [Go toolchain](../SUPPORT.md) already installed. These POSIX shell commands use only local Go tools and sources. The Go build cache and temporary directory must be writable.

```sh
export CGO_ENABLED=0 GOPROXY=off GOTOOLCHAIN=local
go version
go env GOCACHE GOTMPDIR
go test -short -count=1 ./radlib/text/fts ./radlib/storage/kv/table ./radui/widget/widgettest
```

These are useful initial checks in a restricted environment. The widget test harness renders offscreen. Other headless tests may still use local services.

## Local fixtures

Disabling module downloads leaves the test process's network permissions unchanged. The Go short flag lets individual tests opt out of longer work. Neither setting ensures that tests avoid sockets.

| Suite | Fixture to check |
| --- | --- |
| [HLS](../radlib/media/hls/hls_test.go), [server-sent events](../radlib/net/sse/sse_test.go), [page metadata](../radlib/web/pagemeta/pagemeta_test.go) | HTTP test servers bind ephemeral loopback ports. |
| [Accessibility on Linux](../radui/a11y/atspi_linux_test.go) | A private `dbus-daemon` on a Unix socket in a temporary directory. Without `dbus-daemon` on PATH these tests skip. See [RadUI testing](../radui/README.md) for desktop dependencies. |
| [D-Bus](../radlib/sys/dbus/peercred_test.go), [single instance](../radlib/app/instance/accept_test.go) | Unix sockets in temporary directories. |

## Preflight

On Linux, before a long run,

```sh
ip addr show lo        # UP, with 127.0.0.1
command -v dbus-daemon # no output: the D-Bus fixtures will skip
echo "$TMPDIR"         # keep it short: a Unix socket path holds about 100 bytes
```

For example, this command exercises one loopback fixture.

```sh
go test -short -count=1 -v -run '^TestSegments$' ./radlib/media/hls
```

If the first error is a denied bind to 127.0.0.1 or ::1, the server could not start. If it is "network is unreachable" on a loopback address, the loopback interface is down, and a client may retry for a minute or more before it gives up. Compare the same command in a test environment that permits loopback. A denied Unix socket or missing bus daemon calls for a separate check of local IPC. Keep the failed run and record the environment difference. A failure after the fixture starts needs its own diagnosis.

## Reporting coverage

For a test dashboard use the JSON event stream, for example

```sh
go test -short -count=1 -json ./radlib/media/hls ./radlib/net/sse ./radlib/web/pagemeta ./radui/a11y
```

Check the command exit status. Group events by Package. A final pass with an empty Test field covers the package. It can coexist with skipped tests. Count named pass, fail and skip events separately, including subtests if reporting them. Preserve the first failure and its preceding output, since later successes can push the cause out of a bounded log. Flag missing package results on cancellation or build failure.

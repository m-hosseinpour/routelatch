# External Xray test fixture module

This nested Go module pins the upstream Xray 26.12.22 source (tag v26.12.22,
commit cb0b20ee851d) used by the
engine and acceptance tests to build a real external `xray` binary:

```sh
go build -mod=readonly -o xray github.com/xtls/xray-core/main
```

It is separate from the root module because the root module keeps the pinned,
patched Xray core for the privileged TUN helper unchanged. Tests clear
`GOFLAGS` when building this fixture so the root module's TUN overlay does not
apply to it. The fixture is test-only and is never shipped.

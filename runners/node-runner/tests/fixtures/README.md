# Test fixtures

`simpleIO_direct_control_goose.cfg` is copied verbatim from `libiec61850`
v1.6.1's own `dotnet/server_goose_publisher/simpleIO_direct_control_goose.cfg`
(LGPL-3.0, same as the rest of `libiec61850`) -- a real `ConfigFileParser`
model with a GOOSE control block already defined, used by
`test_protocols_goose.py`'s `GooseIcdStack` tests instead of authoring a
throwaway one by hand. It is exactly the kind of `.cfg` a scenario author
would generate offline from a real `.icd` via `genconfig.jar` (see
`runner.protocols.goose`'s module docstring).

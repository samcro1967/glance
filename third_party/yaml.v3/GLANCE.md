# Go YAML local maintenance patches

This directory contains source from [gopkg.in/yaml.v3 v3.0.1](https://pkg.go.dev/gopkg.in/yaml.v3@v3.0.1). See `LICENSE` and `NOTICE` for the upstream license and attribution. The upstream Go module archive has checksum `h1:fxVm/GzAzEWqLHuvctI91KS9hhNmmWOoWu0XTYJS7CA=`.

The canonical loader and the test production overlay helper both use this package. The version-specific Go module replacement keeps their import paths and selected dependency version. The upstream `yaml.Node` gives the start of a node and has no exclusive scalar token end. The scanner already supplies the needed start and end marks for actual scalar tokens.

The Glance change carries the scanner's scalar start mark and decorator flag on the existing scalar event, then optionally records the start and exclusive end on the node made from that event. `ParseScalarSpans` uses the same decoder and requires a single document. Alias references and parser-synthesized empty values have no scalar token. Existing decoding and encoding entry points keep their behavior and allocate no span map. The scalar-span change does not modify the scanner, grammar, resolver, encoder or public node layout.

## Numeric conversion safety

Glance also maintains narrowly scoped numeric conversion corrections identified during CodeQL security review:

- Floating-point values must be within the signed or unsigned 64-bit conversion range before conversion to an integer. Negative unsigned inputs, out-of-range values, infinities and NaN are rejected for integer destinations.
- Signed floating-point conversion uses a typed, range-checked helper before destination-width validation.
- Existing destination-width overflow checks, duration handling and truncation of supported fractional values are retained.
- Integer resolution checks native integer bounds before conversion and retains int64 values when they cannot be represented as int. This also removes unconditional narrowing in the negative binary and octal fallback branches.
- Regression tests cover numeric boundaries, invalid conversions and decimal, hexadecimal, binary and octal integer resolution.
- The existing minimum-int64 fixture uses an architecture-aware expected type without weakening its assertions.

The numeric corrections do not change the supported YAML grammar, scalar-span metadata or public node layout.

Glance maintainers own this source pin. On upgrade, verify the original archive checksum, review upstream fixes and both local patch sets, then run `make test-yaml-parser`, `GOARCH=386 CGO_ENABLED=0 make test-yaml-parser` and `make check`. Remove the replacement if a compatible upstream API provides the same token ranges and equivalent numeric conversion safeguards. Review upstream advisories for the pinned version even when automated scanners report the module as a local replacement. The local pin adds no new runtime dependency.

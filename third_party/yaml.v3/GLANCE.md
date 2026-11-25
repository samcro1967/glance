# Go YAML scalar token spans

This directory contains source from [gopkg.in/yaml.v3 v3.0.1](https://pkg.go.dev/gopkg.in/yaml.v3@v3.0.1). See `LICENSE` and `NOTICE` for the upstream license and attribution. The upstream Go module archive has checksum `h1:fxVm/GzAzEWqLHuvctI91KS9hhNmmWOoWu0XTYJS7CA=`.

The canonical loader and the test production overlay helper both use this package. The version-specific Go module replacement keeps their import paths and selected dependency version. The upstream `yaml.Node` gives the start of a node and has no exclusive scalar token end. The scanner already supplies the needed start and end marks for actual scalar tokens.

The Glance change carries the scanner's scalar start mark and decorator flag on the existing scalar event, then optionally records the start and exclusive end on the node made from that event. `ParseScalarSpans` uses the same decoder and requires a single document. Alias references and parser-synthesized empty values have no scalar token. Existing decoding and encoding entry points keep their behavior and allocate no span map. The change does not modify the scanner, grammar, resolver, encoder or public node layout.

Glance maintainers own this source pin. On upgrade, verify the original archive checksum, review upstream fixes and the metadata patch, then run `make test-yaml-parser` and `make check`. Remove the replacement if a compatible upstream API provides the same token ranges. Review upstream advisories for the pinned version even when automated scanners report the module as a local replacement. The local pin adds no new runtime dependency.

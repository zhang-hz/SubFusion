// Package legacyini imports ACL4SSR/subconverter INI routing configuration and
// converts it into SubFusion's native routing model.
//
// The import is a one-shot conversion: INI documents, item-level fragments,
// whole-file imports, ordered layers, zip bundles, remote references and native
// routing YAML imports are resolved into a domain.Routing value together with an
// import tree and report. INI is never a runtime dependency; ruleset URLs are
// stored as metadata only and rule content is inlined later by the routing
// compiler.
//
// Security boundaries: local references must stay inside ImportRequest.ImportRoot,
// symlinks are re-evaluated before reading, zip members are checked for zip
// slips, and URLs are fetched through a Fetcher that rejects private, loopback,
// link-local and metadata targets unless the request explicitly allows them.
package legacyini

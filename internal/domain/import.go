package domain

// ImportNode is one layer of an INI import: an entry file, an explicitly
// supplied layer, a fragment or an expanded document. Hash is the SHA-256 of
// the referenced content and is used for diffing and caching.
type ImportNode struct {
	Ref      string       `json:"ref"`
	Kind     string       `json:"kind"`   // entry/layer/fragment/document
	Source   string       `json:"source"` // file/url/zip
	Hash     string       `json:"hash"`
	Children []ImportNode `json:"children,omitempty"`
	Items    int          `json:"items"`
	Warnings []Diagnostic `json:"warnings,omitempty"`
}

// ImportTree is the documented name of the import hierarchy root.
type ImportTree = ImportNode

// Duplicate is one duplicate or conflicting definition detected during import;
// the last definition wins but every occurrence is reported.
type Duplicate struct {
	Kind     string   `json:"kind"` // group/ruleset/rule
	Name     string   `json:"name"`
	Location Location `json:"location,omitempty"`
}

// ImportReport summarizes an import and carries the warnings/errors that do not
// block conversion by themselves.
type ImportReport struct {
	Tree        ImportNode   `json:"tree"`
	Groups      int          `json:"groups"`
	Rulesets    int          `json:"rulesets"`
	Rules       int          `json:"rules"`
	Duplicates  []Duplicate  `json:"duplicates,omitempty"`
	Unsupported []Diagnostic `json:"unsupported,omitempty"`
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
}

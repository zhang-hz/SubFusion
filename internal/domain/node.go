package domain

// NodeReference is a field inside a node mapping whose value points at a group
// or another node and therefore must be rewritten when names change. The
// canonical case is "dialer-proxy".
type NodeReference struct {
	Field  string `json:"field" yaml:"field"`
	Target string `json:"target" yaml:"target"`
}

// Node is one entry of a source "proxies" sequence. Raw preserves the original
// mapping so unknown and new mihomo fields survive fusion untouched.
type Node struct {
	Raw         map[string]any  `json:"raw" yaml:"raw"`
	SourceID    string          `json:"source_id" yaml:"source_id"`
	SourceIndex int             `json:"source_index" yaml:"source_index"`
	FinalName   string          `json:"final_name" yaml:"final_name"`
	Fingerprint string          `json:"fingerprint" yaml:"fingerprint"`
	Domains     []string        `json:"domains,omitempty" yaml:"domains,omitempty"`
	References  []NodeReference `json:"references,omitempty" yaml:"references,omitempty"`
}

// NodePool is the stable, ordered node set of one profile. Nodes keeps source
// nodes in profile source order followed by source order; BaseNodes holds static
// nodes contributed by the base configuration and is numbered -1 for
// "!!GROUPID" expansion.
type NodePool struct {
	Nodes     []Node `json:"nodes"`
	BaseNodes []Node `json:"base_nodes,omitempty"`
}

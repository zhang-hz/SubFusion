package domain

// DNS keys generated from airport sources. They are owned by the DNS planner:
// a profile base never owns them, and a legacy base carrying them is ignored
// during generation.
const (
	DNSProxyServerNameserver       = "proxy-server-nameserver"
	DNSProxyServerNameserverPolicy = "proxy-server-nameserver-policy"
)

// ResolverOrigin names the source DNS field a resolver was derived from. The
// order below is the derivation priority.
type ResolverOrigin string

const (
	ResolverOriginProxyServerNameserver ResolverOrigin = "proxy-server-nameserver"
	ResolverOriginSelfDeref             ResolverOrigin = "self-deref"
	ResolverOriginNameserverPolicy      ResolverOrigin = "nameserver-policy"
	ResolverOriginNameserver            ResolverOrigin = "nameserver"
)

// ResolverScope is the derived "source node domain -> source resolver" result.
// It exists only during generation and is written to
// "proxy-server-nameserver-policy" and the DNS matrix; it is never stored as
// user-editable configuration.
type ResolverScope struct {
	SourceID string         `json:"source_id"`
	Domains  []string       `json:"domains"`
	Servers  []string       `json:"servers"`
	Origin   ResolverOrigin `json:"origin"`
	Warnings []string       `json:"warnings,omitempty"`
}

// PolicyEntry is one ordered "domain -> DNS servers" entry of the generated
// proxy-server-nameserver-policy. Domain keeps the exact policy key (plain
// domain, "+.suffix", "geosite:" or "rule-set:"); base entries come first and
// source-derived exact domains follow in stable order.
type PolicyEntry struct {
	Domain  string   `json:"domain"`
	Servers []string `json:"servers"`
}

// Hosts is a mihomo hosts mapping. Values are preserved as decoded so scalar
// and list forms survive fusion; base hosts win over source hosts.
type Hosts map[string]any

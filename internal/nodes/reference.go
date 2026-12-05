package nodes

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"subfusion/internal/domain"
)

// referenceTable maps stale source-internal names to the final names of the
// assembled node pool, the base static nodes and (optionally) final routing
// group names.
type referenceTable struct {
	bySource     []map[string]string
	base         map[string]string
	finalTargets map[string]struct{}
	global       map[string]map[string]struct{}
}

// newReferenceTable builds the resolution table from source name maps, base
// static nodes and the routing group names known before routing compilation.
func newReferenceTable(bySource []map[string]string, pool *domain.NodePool, groupNames []string) *referenceTable {
	table := &referenceTable{
		bySource:     bySource,
		base:         make(map[string]string),
		finalTargets: make(map[string]struct{}),
		global:       make(map[string]map[string]struct{}),
	}
	for _, node := range pool.Nodes {
		table.finalTargets[node.FinalName] = struct{}{}
	}
	for _, node := range pool.BaseNodes {
		table.finalTargets[node.FinalName] = struct{}{}
		table.base[node.FinalName] = node.FinalName
	}
	for _, group := range groupNames {
		if group != "" {
			table.finalTargets[group] = struct{}{}
		}
	}
	for _, names := range bySource {
		for oldName, finalName := range names {
			set := table.global[oldName]
			if set == nil {
				set = make(map[string]struct{}, 1)
				table.global[oldName] = set
			}
			set[finalName] = struct{}{}
		}
	}
	for finalName := range table.finalTargets {
		set := table.global[finalName]
		if set == nil {
			set = make(map[string]struct{}, 1)
			table.global[finalName] = set
		}
		set[finalName] = struct{}{}
	}
	return table
}

// resolve maps target to its final name.
//
// found=false means no node, base node or routing group carries the target;
// ambiguous=true means the target exists in several sources under the same
// original name and cannot be resolved uniquely.
func (t *referenceTable) resolve(sourceIndex int, target string) (final string, found, ambiguous bool) {
	candidates := []string{target}
	if trimmed := strings.TrimSpace(target); trimmed != target {
		candidates = append(candidates, trimmed)
	}
	for _, candidate := range candidates {
		if sourceIndex >= 0 && sourceIndex < len(t.bySource) {
			if finalName, ok := t.bySource[sourceIndex][candidate]; ok {
				return finalName, true, false
			}
		}
		if finalName, ok := t.base[candidate]; ok {
			return finalName, true, false
		}
		if _, ok := t.finalTargets[candidate]; ok {
			return candidate, true, false
		}
		if set := t.global[candidate]; set != nil {
			switch len(set) {
			case 1:
				for finalName := range set {
					return finalName, true, false
				}
			case 0:
			default:
				return "", false, true
			}
		}
	}
	return "", false, false
}

// rewriteNodeReferences rewrites dialer-proxy references from stale source names
// to final names. It returns the missing and ambiguous reference descriptions.
func rewriteNodeReferences(pool *domain.NodePool, table *referenceTable) (missing, ambiguous []string) {
	rewrite := func(node *domain.Node, sourceIndex int) {
		value, ok := node.Raw["dialer-proxy"]
		if !ok {
			return
		}
		target, ok := value.(string)
		if !ok {
			missing = append(missing, fmt.Sprintf("%s: dialer-proxy is not a string", node.FinalName))
			return
		}
		if strings.TrimSpace(target) == "" {
			return
		}
		finalName, found, isAmbiguous := table.resolve(sourceIndex, target)
		switch {
		case isAmbiguous:
			ambiguous = append(ambiguous, fmt.Sprintf("%s: dialer-proxy target %q matches several sources", node.FinalName, target))
		case !found:
			missing = append(missing, fmt.Sprintf("%s: dialer-proxy target %q not found", node.FinalName, target))
		default:
			node.Raw["dialer-proxy"] = finalName
			node.References = append(node.References, domain.NodeReference{Field: "dialer-proxy", Target: finalName})
		}
	}
	for i := range pool.Nodes {
		rewrite(&pool.Nodes[i], pool.Nodes[i].SourceIndex)
	}
	for i := range pool.BaseNodes {
		rewrite(&pool.BaseNodes[i], -1)
	}
	return missing, ambiguous
}

// NameTable derives the stale-source-name -> final-name table of an assembled
// node pool. DNS "#name" fragments and preview reference reports use it: the
// snapshot keeps the source name while the pool keeps only final names, and the
// fingerprint (which excludes name) joins the two views.
func NameTable(sources []domain.SourceSnapshot, pool domain.NodePool) map[string]string {
	byFingerprint := make(map[string]string, len(pool.Nodes))
	for _, node := range pool.Nodes {
		if node.Fingerprint != "" {
			byFingerprint[node.Fingerprint] = node.FinalName
		}
	}
	table := make(map[string]string, len(byFingerprint))
	for _, snapshot := range sources {
		for _, node := range snapshot.Nodes {
			staleName, _ := node.Raw["name"].(string)
			if staleName == "" {
				continue
			}
			if finalName, ok := byFingerprint[Fingerprint(node.Raw)]; ok {
				table[staleName] = finalName
			}
		}
	}
	for _, node := range pool.BaseNodes {
		table[node.FinalName] = node.FinalName
	}
	return table
}

// interfaceNamePattern matches the network-interface style DNS tags mihomo
// accepts next to `#RULES` and `#h3=true`: those are not proxy/group references.
var interfaceNamePattern = regexp.MustCompile(`(?i)^(?:en|eth|utun|tun|tap|wlan|wl|ppp|br|lo|bond|docker|veth|ipsec|tailscale|wg|rmnet|wwan|usb)\w*$`)

// RewriteDNSServers rewrites the "#name" fragment of DNS server entries using
// names (stale source name -> final name). Non-reference fragments (#RULES,
// key=value parameters, interface names) are preserved. A fragment that names
// no known proxy/group is reported as an REF_GROUP error diagnostic; callers
// collect the diagnostics and fail generation.
func RewriteDNSServers(servers []string, names map[string]string) ([]string, domain.Diagnostics) {
	finalTargets := make(map[string]struct{}, len(names))
	for staleName, finalName := range names {
		finalTargets[staleName] = struct{}{}
		finalTargets[finalName] = struct{}{}
	}
	rewritten := make([]string, 0, len(servers))
	var missing []string
	for _, server := range servers {
		index := strings.IndexByte(server, '#')
		if index < 0 {
			rewritten = append(rewritten, server)
			continue
		}
		base, fragment := server[:index], server[index+1:]
		tokens := strings.Split(fragment, "&")
		if len(tokens) == 0 || tokens[0] == "" {
			rewritten = append(rewritten, server)
			continue
		}
		token := tokens[0]
		if mapped, ok := names[token]; ok {
			tokens[0] = mapped
			rewritten = append(rewritten, base+"#"+strings.Join(tokens, "&"))
			continue
		}
		if _, ok := finalTargets[token]; ok {
			rewritten = append(rewritten, server)
			continue
		}
		if unescaped, err := url.PathUnescape(token); err == nil {
			if mapped, ok := names[unescaped]; ok {
				tokens[0] = mapped
				rewritten = append(rewritten, base+"#"+strings.Join(tokens, "&"))
				continue
			}
			if _, ok := finalTargets[unescaped]; ok {
				rewritten = append(rewritten, server)
				continue
			}
		}
		if isNonGroupTag(token) {
			rewritten = append(rewritten, server)
			continue
		}
		missing = append(missing, fmt.Sprintf("%s: DNS tag %q not found", server, token))
		rewritten = append(rewritten, server)
	}
	if len(missing) > 0 {
		return rewritten, domain.Diagnostics{{
			Severity: domain.SeverityError,
			Code:     CodeRefGroup,
			Scope:    domain.ScopeDNS,
			Location: domain.Location{"missing": missing},
			Message:  fmt.Sprintf("%d DNS server tag reference(s) have no target", len(missing)),
			Hint:     "point the DNS tag at an existing proxy or group, or remove it",
		}}
	}
	return rewritten, nil
}

// isNonGroupTag reports a DNS fragment that is not a proxy/group reference.
func isNonGroupTag(token string) bool {
	if token == "" {
		return true
	}
	if strings.EqualFold(token, "RULES") {
		return true
	}
	if strings.ContainsAny(token, "=:") {
		return true
	}
	return interfaceNamePattern.MatchString(token)
}

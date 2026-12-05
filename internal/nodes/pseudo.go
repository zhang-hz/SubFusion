// Package nodes implements the fixed-order node pipeline: pseudo-node filtering,
// per-source include/exclude, global include/exclude, old-emoji removal, rename,
// emoji, airport prefix, duplicate naming/deduplication, reference rewriting and
// node-pool assembly.
package nodes

import "regexp"

// defaultPseudoPatterns are the built-in information-node patterns: traffic,
// expiry, reset, package, website and announcement nodes that airports publish
// next to real proxies.
var defaultPseudoPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(剩余|已用|总)流量`),
	regexp.MustCompile(`(?i)距离下次重置`),
	regexp.MustCompile(`(?i)(套餐|订阅)到期`),
	regexp.MustCompile(`(?i)(过期|到期)时间`),
	regexp.MustCompile(`(?i)流量重置`),
	regexp.MustCompile(`(?i)(套餐|续费|购买|官网|网站|网址|客服|邀请|公告|通知|频道)`),
	regexp.MustCompile(`(?i)\b(expire[sd]?|expiry|traffic|remaining|website|official|subscribe|renew|telegram)\b`),
}

// DefaultPseudoPatterns returns a copy of the built-in pseudo-node patterns.
func DefaultPseudoPatterns() []*regexp.Regexp {
	return append([]*regexp.Regexp(nil), defaultPseudoPatterns...)
}

// compiledSource is the compiled per-source filtering configuration.
type compiledSource struct {
	include      []*regexp.Regexp
	exclude      []*regexp.Regexp
	pseudo       []*regexp.Regexp
	disableBuilt bool
}

// compiledNodeOps is the compiled global node-operation configuration.
type compiledNodeOps struct {
	include []*regexp.Regexp
	exclude []*regexp.Regexp
	renames []renameRule
	emoji   []emojiRule
	// customPseudo patterns come from NodeInput.Pseudo and always apply.
	customPseudo []*regexp.Regexp
}

// matchesAny reports whether name matches at least one pattern.
func matchesAny(patterns []*regexp.Regexp, name string) bool {
	for _, pattern := range patterns {
		if pattern.MatchString(name) {
			return true
		}
	}
	return false
}

// isPseudo reports whether name is an information node.
func (c *compiledNodeOps) isPseudo(name string, source *compiledSource) bool {
	if source != nil && !source.disableBuilt && matchesAny(defaultPseudoPatterns, name) {
		return true
	}
	if matchesAny(c.customPseudo, name) {
		return true
	}
	if source != nil && matchesAny(source.pseudo, name) {
		return true
	}
	return false
}

// sourceFilter drops nodes through per-source include/exclude.
func (s *compiledSource) sourceFilter(name string) bool {
	if s == nil {
		return true
	}
	if len(s.include) > 0 && !matchesAny(s.include, name) {
		return false
	}
	return !matchesAny(s.exclude, name)
}

// globalFilter drops nodes through the routing-level include/exclude.
func (c *compiledNodeOps) globalFilter(name string) bool {
	if len(c.include) > 0 && !matchesAny(c.include, name) {
		return false
	}
	return !matchesAny(c.exclude, name)
}

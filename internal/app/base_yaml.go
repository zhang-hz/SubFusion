package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
)

// baseDocument is one parsed profile base YAML document. mapping is the
// decoded value used for validation and effective-value extraction; root is the
// YAML node tree used to edit the document while preserving comments, key order
// and unknown sections. When the document uses aliases or merge keys, preserve
// is false and edits fall back to the decoded mapping so alias semantics are
// never broken.
type baseDocument struct {
	raw      string
	root     *yaml.Node
	mapping  map[string]any
	preserve bool
}

// baseFieldEdit is one normalized structured edit on a Base mapping. Delete
// removes the key; Nested merges subkeys of a mapping field; Value replaces the
// key's value.
type baseFieldEdit struct {
	Key    string
	Delete bool
	Value  any
	Nested []baseFieldEdit
}

// parseBaseDocument parses a profile base override. Empty content is a valid
// empty base; non-empty content must be one YAML mapping document.
func parseBaseDocument(raw string) (baseDocument, error) {
	if strings.TrimSpace(raw) == "" {
		return baseDocument{raw: raw, mapping: map[string]any{}, preserve: true}, nil
	}
	decoder := yaml.NewDecoder(strings.NewReader(raw))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		if errors.Is(err, io.EOF) {
			return baseDocument{}, errors.New("base document is empty")
		}
		return baseDocument{}, err
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return baseDocument{}, err
		}
		return baseDocument{}, errors.New("base must be a single YAML document")
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return baseDocument{}, errors.New("base YAML document is empty")
	}
	root := document.Content[0]
	if root.Kind != yaml.MappingNode {
		return baseDocument{}, errors.New("base must be a YAML mapping")
	}
	var mapping map[string]any
	if err := root.Decode(&mapping); err != nil {
		return baseDocument{}, err
	}
	if mapping == nil {
		mapping = map[string]any{}
	}
	return baseDocument{
		raw:      raw,
		root:     root,
		mapping:  mapping,
		preserve: !containsAliasOrMerge(root),
	}, nil
}

// dnsPatchEdits converts one DNS patch into ordered Base edits. Only fields
// present in the patch are returned; a null field becomes a delete edit.
func dnsPatchEdits(in Nullable[BaseDNSPatch]) ([]baseFieldEdit, domain.Diagnostics) {
	if !in.Set || in.Null {
		return nil, nil
	}
	patch := in.Value
	var edits []baseFieldEdit
	var diags domain.Diagnostics

	addScalar := func(key string, field Nullable[bool]) {
		if !field.Set {
			return
		}
		if field.Null {
			edits = append(edits, baseFieldEdit{Key: key, Delete: true})
			return
		}
		edits = append(edits, baseFieldEdit{Key: key, Value: field.Value})
	}
	addString := func(key string, field Nullable[string], transform func(string) any) {
		if !field.Set {
			return
		}
		if field.Null {
			edits = append(edits, baseFieldEdit{Key: key, Delete: true})
			return
		}
		value := strings.TrimSpace(field.Value)
		if transform != nil {
			edits = append(edits, baseFieldEdit{Key: key, Value: transform(value)})
			return
		}
		edits = append(edits, baseFieldEdit{Key: key, Value: value})
	}
	addList := func(key string, field Nullable[[]string]) {
		if !field.Set {
			return
		}
		if field.Null {
			edits = append(edits, baseFieldEdit{Key: key, Delete: true})
			return
		}
		edits = append(edits, baseFieldEdit{Key: key, Value: normalizedStrings(field.Value)})
	}

	addScalar("enable", patch.Enable)
	addString("listen", patch.Listen, nil)
	addScalar("ipv6", patch.IPv6)
	addString("enhanced-mode", patch.EnhancedMode, nil)
	addString("fake-ip-range", patch.FakeIPRange, nil)
	addList("fake-ip-filter", patch.FakeIPFilter)
	addScalar("use-hosts", patch.UseHosts)
	addScalar("respect-rules", patch.RespectRules)
	addList("default-nameserver", patch.DefaultNameserver)
	addList("nameserver", patch.Nameserver)
	addList("fallback", patch.Fallback)

	if patch.FallbackFilter.Set {
		if patch.FallbackFilter.Null {
			edits = append(edits, baseFieldEdit{Key: "fallback-filter", Delete: true})
		} else {
			nested := fallbackFilterPatchEdits(patch.FallbackFilter.Value)
			if len(nested) > 0 {
				edits = append(edits, baseFieldEdit{Key: "fallback-filter", Nested: nested})
			}
		}
	}
	if patch.NameserverPolicy.Set {
		if patch.NameserverPolicy.Null {
			edits = append(edits, baseFieldEdit{Key: "nameserver-policy", Delete: true})
		} else {
			raw := make(map[string]any, len(patch.NameserverPolicy.Value))
			for key, servers := range patch.NameserverPolicy.Value {
				raw[key] = append([]string(nil), servers...)
			}
			normalized, policyDiags := extractNameserverPolicy(raw)
			diags = append(diags, policyDiags...)
			edits = append(edits, baseFieldEdit{Key: "nameserver-policy", Value: normalized})
		}
	}
	return edits, diags
}

// fallbackFilterPatchEdits converts the nested fallback-filter patch.
func fallbackFilterPatchEdits(patch BaseFallbackFilterPatch) []baseFieldEdit {
	var edits []baseFieldEdit
	if patch.GeoIP.Set {
		if patch.GeoIP.Null {
			edits = append(edits, baseFieldEdit{Key: "geoip", Delete: true})
		} else {
			edits = append(edits, baseFieldEdit{Key: "geoip", Value: patch.GeoIP.Value})
		}
	}
	if patch.GeoIPCode.Set {
		if patch.GeoIPCode.Null {
			edits = append(edits, baseFieldEdit{Key: "geoip-code", Delete: true})
		} else {
			edits = append(edits, baseFieldEdit{Key: "geoip-code", Value: strings.TrimSpace(patch.GeoIPCode.Value)})
		}
	}
	if patch.GeoSite.Set {
		if patch.GeoSite.Null {
			edits = append(edits, baseFieldEdit{Key: "geosite", Delete: true})
		} else {
			edits = append(edits, baseFieldEdit{Key: "geosite", Value: normalizedStrings(patch.GeoSite.Value)})
		}
	}
	if patch.IPCIDR.Set {
		if patch.IPCIDR.Null {
			edits = append(edits, baseFieldEdit{Key: "ipcidr", Delete: true})
		} else {
			edits = append(edits, baseFieldEdit{Key: "ipcidr", Value: normalizedStrings(patch.IPCIDR.Value)})
		}
	}
	if patch.Domain.Set {
		if patch.Domain.Null {
			edits = append(edits, baseFieldEdit{Key: "domain", Delete: true})
		} else {
			edits = append(edits, baseFieldEdit{Key: "domain", Value: normalizedStrings(patch.Domain.Value)})
		}
	}
	return edits
}

// geoIPPatchEdits converts one GeoIP patch into ordered Base edits.
func geoIPPatchEdits(in Nullable[BaseGeoIPPatch]) ([]baseFieldEdit, domain.Diagnostics) {
	if !in.Set || in.Null {
		return nil, nil
	}
	patch := in.Value
	var edits []baseFieldEdit

	if patch.GeodataMode.Set {
		if patch.GeodataMode.Null {
			edits = append(edits, baseFieldEdit{Key: "geodata-mode", Delete: true})
		} else {
			edits = append(edits, baseFieldEdit{Key: "geodata-mode", Value: patch.GeodataMode.Value})
		}
	}
	if patch.GeodataLoader.Set {
		if patch.GeodataLoader.Null {
			edits = append(edits, baseFieldEdit{Key: "geodata-loader", Delete: true})
		} else {
			edits = append(edits, baseFieldEdit{Key: "geodata-loader", Value: strings.TrimSpace(patch.GeodataLoader.Value)})
		}
	}
	if patch.GeoAutoUpdate.Set {
		if patch.GeoAutoUpdate.Null {
			edits = append(edits, baseFieldEdit{Key: "geo-auto-update", Delete: true})
		} else {
			edits = append(edits, baseFieldEdit{Key: "geo-auto-update", Value: patch.GeoAutoUpdate.Value})
		}
	}
	if patch.GeoUpdateInterval.Set {
		if patch.GeoUpdateInterval.Null {
			edits = append(edits, baseFieldEdit{Key: "geo-update-interval", Delete: true})
		} else {
			edits = append(edits, baseFieldEdit{Key: "geo-update-interval", Value: patch.GeoUpdateInterval.Value})
		}
	}
	if patch.GeoXURL.Set {
		if patch.GeoXURL.Null {
			edits = append(edits, baseFieldEdit{Key: "geox-url", Delete: true})
		} else {
			var nested []baseFieldEdit
			addURL := func(key string, field Nullable[string]) {
				if !field.Set {
					return
				}
				if field.Null {
					nested = append(nested, baseFieldEdit{Key: key, Delete: true})
					return
				}
				nested = append(nested, baseFieldEdit{Key: key, Value: strings.TrimSpace(field.Value)})
			}
			addURL("geoip", patch.GeoXURL.Value.GeoIP)
			addURL("geosite", patch.GeoXURL.Value.GeoSite)
			addURL("mmdb", patch.GeoXURL.Value.MMDB)
			addURL("asn", patch.GeoXURL.Value.ASN)
			if len(nested) > 0 {
				edits = append(edits, baseFieldEdit{Key: "geox-url", Nested: nested})
			}
		}
	}
	return edits, nil
}

// normalizedStrings trims list entries and drops empty strings (documented
// no-ops).
func normalizedStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

// applyBaseEdits applies the DNS and GeoIP edits to a parsed base document and
// returns the new raw YAML. changed is false when no field was actually
// modified, in which case the original raw text is returned untouched.
func applyBaseEdits(doc baseDocument, dnsEdits, geoEdits []baseFieldEdit) (string, bool, error) {
	if len(dnsEdits) == 0 && len(geoEdits) == 0 {
		return doc.raw, false, nil
	}
	if !doc.preserve {
		return applyBaseEditsToMapping(doc, dnsEdits, geoEdits)
	}
	root := doc.root
	if root == nil {
		root = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	changed := false
	if len(dnsEdits) > 0 {
		sectionChanged, err := applyNodeSectionEdits(root, "dns", dnsEdits)
		if err != nil {
			return "", false, err
		}
		changed = changed || sectionChanged
	}
	if len(geoEdits) > 0 {
		rootChanged, err := applyNodeEdits(root, geoEdits)
		if err != nil {
			return "", false, err
		}
		changed = changed || rootChanged
	}
	if !changed {
		return doc.raw, false, nil
	}
	if len(root.Content) == 0 {
		return "", true, nil
	}
	encoded, err := encodeBaseNode(root)
	if err != nil {
		return "", false, err
	}
	return encoded, true, nil
}

// applyBaseEditsToMapping is the alias/merge-safe fallback: edits are applied
// to the decoded mapping and the document is re-encoded with sorted keys.
func applyBaseEditsToMapping(doc baseDocument, dnsEdits, geoEdits []baseFieldEdit) (string, bool, error) {
	mapping := cloneBaseMapping(doc.mapping)
	changed := false
	if len(dnsEdits) > 0 {
		sectionChanged, err := applyMapSectionEdits(mapping, "dns", dnsEdits)
		if err != nil {
			return "", false, err
		}
		changed = changed || sectionChanged
	}
	if len(geoEdits) > 0 {
		rootChanged := applyMapEdits(mapping, geoEdits)
		changed = changed || rootChanged
	}
	if !changed {
		return doc.raw, false, nil
	}
	if len(mapping) == 0 {
		return "", true, nil
	}
	encoded, err := encodeBaseMapping(mapping)
	if err != nil {
		return "", false, err
	}
	return encoded, true, nil
}

// applyNodeSectionEdits applies edits to one top-level mapping section.
func applyNodeSectionEdits(root *yaml.Node, section string, edits []baseFieldEdit) (bool, error) {
	if root.Kind != yaml.MappingNode {
		return false, errors.New("base root must be a mapping")
	}
	target := mappingValueNode(root, section)
	created := false
	if target == nil {
		if !editsHaveEffect(edits) {
			return false, nil
		}
		target = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mappingSetNode(root, section, target)
		created = true
	} else if target.Kind != yaml.MappingNode {
		return false, fmt.Errorf("base %s must be a mapping", section)
	}
	nestedChanged, err := applyNodeEdits(target, edits)
	if err != nil {
		return created, err
	}
	changed := created || nestedChanged
	if nestedChanged && len(target.Content) == 0 {
		mappingDeleteNode(root, section)
		changed = true
	}
	return changed, nil
}

// applyNodeEdits applies edits to one mapping node.
func applyNodeEdits(mapping *yaml.Node, edits []baseFieldEdit) (bool, error) {
	changed := false
	for _, edit := range edits {
		if edit.Delete {
			if mappingDeleteNode(mapping, edit.Key) {
				changed = true
			}
			continue
		}
		if edit.Nested != nil {
			existing := mappingValueNode(mapping, edit.Key)
			if existing == nil {
				if !editsHaveEffect(edit.Nested) {
					continue
				}
				existing = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				mappingSetNode(mapping, edit.Key, existing)
				changed = true
			} else if existing.Kind != yaml.MappingNode {
				return false, fmt.Errorf("base %s must be a mapping", edit.Key)
			}
			nestedChanged, err := applyNodeEdits(existing, edit.Nested)
			if err != nil {
				return false, err
			}
			if nestedChanged {
				changed = true
				if len(existing.Content) == 0 {
					mappingDeleteNode(mapping, edit.Key)
				}
			}
			continue
		}
		node, err := baseValueNode(edit.Value)
		if err != nil {
			return false, err
		}
		mappingSetNode(mapping, edit.Key, node)
		changed = true
	}
	return changed, nil
}

// applyMapSectionEdits is the mapping fallback of applyNodeSectionEdits.
func applyMapSectionEdits(root map[string]any, section string, edits []baseFieldEdit) (bool, error) {
	raw, present := root[section]
	var target map[string]any
	created := false
	if !present {
		if !editsHaveEffect(edits) {
			return false, nil
		}
		target = map[string]any{}
		root[section] = target
		created = true
	} else {
		existing, ok := raw.(map[string]any)
		if !ok {
			return false, fmt.Errorf("base %s must be a mapping", section)
		}
		target = existing
	}
	nestedChanged := applyMapEdits(target, edits)
	changed := created || nestedChanged
	if nestedChanged && len(target) == 0 {
		delete(root, section)
		changed = true
	}
	return changed, nil
}

// applyMapEdits applies edits to one decoded mapping.
func applyMapEdits(mapping map[string]any, edits []baseFieldEdit) bool {
	changed := false
	for _, edit := range edits {
		if edit.Delete {
			if _, present := mapping[edit.Key]; present {
				delete(mapping, edit.Key)
				changed = true
			}
			continue
		}
		if edit.Nested != nil {
			existing, present := mapping[edit.Key]
			var target map[string]any
			if !present {
				if !editsHaveEffect(edit.Nested) {
					continue
				}
				target = map[string]any{}
				mapping[edit.Key] = target
				changed = true
			} else {
				typed, ok := existing.(map[string]any)
				if !ok {
					continue
				}
				target = typed
			}
			if applyMapEdits(target, edit.Nested) {
				changed = true
				if len(target) == 0 {
					delete(mapping, edit.Key)
				}
			}
			continue
		}
		mapping[edit.Key] = cloneBaseValue(edit.Value)
		changed = true
	}
	return changed
}

// editsHaveEffect reports whether an edit list contains at least one set/edit
// that would create or change a key. Lists containing only deletes are no-ops
// on a missing target mapping.
func editsHaveEffect(edits []baseFieldEdit) bool {
	for _, edit := range edits {
		if edit.Delete {
			continue
		}
		if edit.Nested != nil {
			if editsHaveEffect(edit.Nested) {
				return true
			}
			continue
		}
		return true
	}
	return false
}

// mappingValueNode returns the value node of one string key, or nil.
func mappingValueNode(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			return mapping.Content[index+1]
		}
	}
	return nil
}

// mappingSetNode replaces the value of key or appends a new key/value pair.
func mappingSetNode(mapping *yaml.Node, key string, value *yaml.Node) {
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			mapping.Content[index+1] = value
			return
		}
	}
	mapping.Content = append(mapping.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

// mappingDeleteNode removes one key/value pair and reports whether it existed.
func mappingDeleteNode(mapping *yaml.Node, key string) bool {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return false
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value != key {
			continue
		}
		mapping.Content = append(mapping.Content[:index], mapping.Content[index+2:]...)
		return true
	}
	return false
}

// baseValueNode encodes one structured patch value as a fresh YAML node.
func baseValueNode(value any) (*yaml.Node, error) {
	switch typed := value.(type) {
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	case string:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: typed}, nil
	case bool:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(typed)}, nil
	case int:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(typed)}, nil
	case []string:
		return stringSequenceNode(typed), nil
	case map[string][]string:
		return policyMappingNode(typed), nil
	case map[string]any:
		return mappingAnyNode(typed)
	default:
		var node yaml.Node
		if err := node.Encode(value); err != nil {
			return nil, fmt.Errorf("encode base value %T: %w", value, err)
		}
		return &node, nil
	}
}

// stringSequenceNode builds a block-style sequence of strings.
func stringSequenceNode(values []string) *yaml.Node {
	node := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, value := range values {
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
	}
	return node
}

// policyMappingNode builds a sorted nameserver-policy mapping.
func policyMappingNode(policy map[string][]string) *yaml.Node {
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	keys := make([]string, 0, len(policy))
	for key := range policy {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
			stringSequenceNode(policy[key]))
	}
	return node
}

// mappingAnyNode builds a sorted mapping node from a decoded mapping.
func mappingAnyNode(mapping map[string]any) (*yaml.Node, error) {
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	keys := make([]string, 0, len(mapping))
	for key := range mapping {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value, err := anyValueNode(mapping[key])
		if err != nil {
			return nil, err
		}
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
	}
	return node, nil
}

// anyValueNode recursively encodes a decoded YAML value.
func anyValueNode(value any) (*yaml.Node, error) {
	switch typed := value.(type) {
	case map[string]any:
		return mappingAnyNode(typed)
	case []any:
		node := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, item := range typed {
			child, err := anyValueNode(item)
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, child)
		}
		return node, nil
	default:
		return baseValueNode(value)
	}
}

// encodeBaseNode encodes a root mapping node with stable 2-space indentation.
func encodeBaseNode(root *yaml.Node) (string, error) {
	document := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root}}
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(document); err != nil {
		return "", fmt.Errorf("encode profile base YAML: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return "", fmt.Errorf("encode profile base YAML: %w", err)
	}
	return buf.String(), nil
}

// encodeBaseMapping encodes a decoded mapping (alias/merge fallback path).
func encodeBaseMapping(mapping map[string]any) (string, error) {
	root, err := mappingAnyNode(mapping)
	if err != nil {
		return "", err
	}
	return encodeBaseNode(root)
}

// containsAliasOrMerge reports whether a YAML node tree uses aliases or merge
// keys; editing such a tree in place could silently change alias targets.
func containsAliasOrMerge(node *yaml.Node) bool {
	if node == nil {
		return false
	}
	if node.Kind == yaml.AliasNode {
		return true
	}
	if node.Kind == yaml.MappingNode {
		for index := 0; index+1 < len(node.Content); index += 2 {
			key := node.Content[index]
			if key.Tag == "!!merge" || key.Value == "<<" {
				return true
			}
		}
	}
	for _, child := range node.Content {
		if containsAliasOrMerge(child) {
			return true
		}
	}
	return false
}

// cloneBaseMapping deep-copies a decoded mapping.
func cloneBaseMapping(mapping map[string]any) map[string]any {
	out := make(map[string]any, len(mapping))
	for key, value := range mapping {
		out[key] = cloneBaseValue(value)
	}
	return out
}

// cloneBaseValue deep-copies one decoded YAML value.
func cloneBaseValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneBaseMapping(typed)
	case map[string][]string:
		out := make(map[string][]string, len(typed))
		for key, servers := range typed {
			out[key] = append([]string(nil), servers...)
		}
		return out
	case []string:
		return append([]string(nil), typed...)
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			out[index] = cloneBaseValue(item)
		}
		return out
	default:
		return value
	}
}

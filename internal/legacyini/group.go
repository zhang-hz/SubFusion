package legacyini

import (
	"fmt"
	"strconv"
	"strings"

	"subfusion/internal/domain"
)

// parseGroup converts one INI custom_proxy_group value into a native group.
//
// The documented grammar is "Name`type`member...`[url]`[times]" with backtick
// separators. select consumes every remaining segment as members;
// url-test/fallback/load-balance need at least five segments and reserve the
// last two for the health-check URL and the interval/timeout/tolerance tuple.
func parseGroup(value string, origin Origin) (domain.Group, domain.Diagnostics) {
	var diagnostics domain.Diagnostics
	segments := strings.Split(value, "`")
	for index := range segments {
		segments[index] = strings.TrimSpace(segments[index])
	}
	if len(segments) < 3 {
		return domain.Group{}, domain.Diagnostics{withLocation(errorDiag(CodeSyntax,
			fmt.Sprintf("group %q needs at least name`type`member segments", value)),
			originLocation(origin, "custom"))}
	}
	name := segments[0]
	if name == "" {
		return domain.Group{}, domain.Diagnostics{withLocation(errorDiag(CodeSyntax,
			"group name must not be empty"), originLocation(origin, "custom"))}
	}
	groupType := domain.GroupType(strings.ToLower(segments[1]))
	if !groupType.Valid() {
		return domain.Group{}, domain.Diagnostics{withLocation(withHint(
			errorDiag(CodeGroupType, fmt.Sprintf("group %q has unsupported type %q", name, segments[1])),
			"supported group types are select, url-test, fallback and load-balance"),
			originLocation(origin, "custom"))}
	}
	group := domain.Group{Name: name, Type: groupType}

	memberStart := 2
	memberEnd := len(segments)
	if groupType != domain.GroupTypeSelect {
		if len(segments) < 5 {
			return domain.Group{}, domain.Diagnostics{withLocation(errorDiag(CodeSyntax,
				fmt.Sprintf("group %q of type %s needs name`type`member`url`times", name, groupType)),
				originLocation(origin, "custom"))}
		}
		memberEnd = len(segments) - 2
		group.URL = segments[len(segments)-2]
		if group.URL == "" {
			return domain.Group{}, domain.Diagnostics{withLocation(errorDiag(CodeSyntax,
				fmt.Sprintf("group %q of type %s requires a health-check URL", name, groupType)),
				originLocation(origin, "custom"))}
		}
		timesDiagnostics := parseGroupTimes(segments[len(segments)-1], origin, name, &group)
		diagnostics = append(diagnostics, timesDiagnostics...)
	}

	for _, raw := range segments[memberStart:memberEnd] {
		if raw == "" {
			continue
		}
		member, memberDiagnostics := parseMember(raw, origin, name)
		diagnostics = append(diagnostics, memberDiagnostics...)
		if memberDiagnostics.HasErrors() {
			continue
		}
		group.Members = append(group.Members, member)
	}
	if len(group.Members) == 0 && !diagnostics.HasErrors() {
		diagnostics = append(diagnostics, withLocation(errorDiag(CodeSyntax,
			fmt.Sprintf("group %q has no members", name)), originLocation(origin, "custom")))
	}
	if diagnostics.HasErrors() {
		return domain.Group{}, diagnostics
	}
	if err := group.Validate(); err != nil {
		diagnostics = append(diagnostics, withLocation(errorDiag(CodeSyntax,
			fmt.Sprintf("group %q is invalid: %v", name, err)), originLocation(origin, "custom")))
	}
	return group, diagnostics
}

// parseGroupTimes parses the documented interval,timeout,tolerance tuple into
// the group. The first segment is the required positive interval; empty timeout
// and tolerance segments mean zero.
func parseGroupTimes(spec string, origin Origin, groupName string, group *domain.Group) domain.Diagnostics {
	location := originLocation(origin, "custom")
	parts := strings.Split(spec, ",")
	if len(parts) > 3 {
		return domain.Diagnostics{withLocation(errorDiag(CodeSyntax,
			fmt.Sprintf("group %q times %q has more than interval,timeout,tolerance", groupName, spec)), location)}
	}
	parse := func(index int, required bool) (int, bool) {
		raw := ""
		if index < len(parts) {
			raw = strings.TrimSpace(parts[index])
		}
		if raw == "" {
			if required {
				return 0, false
			}
			return 0, true
		}
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			return 0, false
		}
		return value, true
	}
	interval, ok := parse(0, true)
	if !ok || interval <= 0 {
		return domain.Diagnostics{withLocation(errorDiag(CodeSyntax,
			fmt.Sprintf("group %q times %q needs a positive interval in seconds", groupName, spec)), location)}
	}
	timeout, ok := parse(1, false)
	if !ok {
		return domain.Diagnostics{withLocation(errorDiag(CodeSyntax,
			fmt.Sprintf("group %q times %q has a non-numeric timeout", groupName, spec)), location)}
	}
	tolerance, ok := parse(2, false)
	if !ok {
		return domain.Diagnostics{withLocation(errorDiag(CodeSyntax,
			fmt.Sprintf("group %q times %q has a non-numeric tolerance", groupName, spec)), location)}
	}
	group.Interval = interval
	group.Timeout = timeout
	group.Tolerance = tolerance
	return nil
}

// parseMember converts one group member selector. Exactly one member key is set.
func parseMember(raw string, origin Origin, groupName string) (domain.Member, domain.Diagnostics) {
	location := originLocation(origin, "custom")
	fail := func(message string) (domain.Member, domain.Diagnostics) {
		return domain.Member{}, domain.Diagnostics{withLocation(errorDiag(CodeMember,
			fmt.Sprintf("group %q member %q: %s", groupName, raw, message)), location)}
	}
	switch {
	case strings.HasPrefix(raw, "script:"):
		return fail("script selectors are not supported")
	case strings.HasPrefix(raw, "[]"):
		name := strings.TrimSpace(raw[2:])
		if name == "" {
			return fail("group reference name must not be empty")
		}
		return domain.Member{Ref: stringPointer(name)}, nil
	case strings.HasPrefix(raw, ".[]"):
		// Historical ACL4SSR typo: a group reference written as ".[]NAME".
		// Normalize the leading dot only; the rest of the member grammar stays
		// strict and other malformed regular expressions still fail with INI010.
		name := strings.TrimSpace(raw[3:])
		if name == "" {
			return fail("group reference name must not be empty")
		}
		compat := withLocation(withHint(warningDiag(CodeCompat,
			fmt.Sprintf("group %q member %q: normalized historical group reference to %q", groupName, raw, "[]"+name)),
			"fix the INI member to start with [] to silence this warning"), location)
		return domain.Member{Ref: stringPointer(name)}, domain.Diagnostics{compat}
	case strings.HasPrefix(raw, "!!"):
		name, value, ok := strings.Cut(raw, "=")
		if !ok {
			return fail("advanced selector expects !!KEY=value")
		}
		selector := strings.ToUpper(strings.TrimSpace(name))
		value = strings.TrimSpace(value)
		if value == "" {
			return fail("advanced selector value must not be empty")
		}
		switch selector {
		case "!!GROUPID":
			return domain.Member{GroupID: stringPointer(value)}, nil
		case "!!INSERT":
			return domain.Member{InsertGroupID: stringPointer(value)}, nil
		case "!!GROUP":
			return domain.Member{SourceGroup: stringPointer(value)}, nil
		case "!!TYPE":
			return domain.Member{NodeType: stringPointer(value)}, nil
		case "!!PORT":
			return domain.Member{Port: stringPointer(value)}, nil
		case "!!SERVER":
			return domain.Member{Server: stringPointer(value)}, nil
		case "!!PROVIDER":
			return fail("provider selectors are not supported")
		default:
			return fail("unsupported advanced selector " + selector)
		}
	}
	diagnostics := validateRE2(raw, origin, fmt.Sprintf("group %q member", groupName))
	if diagnostics.HasErrors() {
		return domain.Member{}, diagnostics
	}
	return domain.Member{Match: stringPointer(raw)}, nil
}

// stringPointer returns a pointer to a copy of value.
func stringPointer(value string) *string {
	copied := value
	return &copied
}

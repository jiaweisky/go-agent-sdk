package computer

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var routeSlotPattern = regexp.MustCompile(`\{(\d+)\}`)

// routeSlotTemplate derives a goal template and its slot values from the
// recorded goal and step arguments: a string argument whose literal text appears
// exactly once in the goal becomes a {n} slot. Longer values win and overlapping
// occurrences are skipped, so each slot maps to one disjoint span (no duplicate
// placeholders, no placeholder text corruption).
func routeSlotTemplate(goal string, steps []Step) (string, []string, int) {
	if goal == "" {
		return "", nil, 0
	}

	seen := map[string]bool{}
	var candidates []string

	for _, step := range steps {
		for _, raw := range step.Args {
			value, ok := raw.(string)
			if !ok || value == "" || seen[value] {
				continue
			}

			seen[value] = true
			if strings.Count(goal, value) == 1 {
				candidates = append(candidates, value)
			}
		}
	}

	if len(candidates) == 0 {
		return goal, nil, 0
	}

	sort.SliceStable(candidates, func(i, j int) bool { return len(candidates[i]) > len(candidates[j]) })

	type span struct {
		start int
		end   int
		value string
	}

	var spans []span

	for _, value := range candidates {
		start := strings.Index(goal, value)
		if start < 0 {
			continue
		}
		end := start + len(value)

		overlaps := false
		for _, existing := range spans {
			if start < existing.end && end > existing.start {
				overlaps = true

				break
			}
		}
		if overlaps {
			continue
		}

		spans = append(spans, span{start: start, end: end, value: value})
	}

	if len(spans) == 0 {
		return goal, nil, 0
	}

	sort.SliceStable(spans, func(i, j int) bool { return spans[i].start < spans[j].start })

	var b strings.Builder

	names := make([]string, len(spans))

	last := 0
	for i, sp := range spans {
		b.WriteString(goal[last:sp.start])
		b.WriteString(fmt.Sprintf("{%d}", i))
		last = sp.end
		names[i] = sp.value
	}

	b.WriteString(goal[last:])

	return b.String(), names, len(spans)
}

// refreshRouteTemplate stores the derived template/slot fields on the route.
func refreshRouteTemplate(route *Route) {
	template, names, slots := routeSlotTemplate(route.Goal, route.Steps)
	route.Template = template
	route.SlotNames = names
	route.Slots = slots
}

// matchRouteTemplate matches goal against template, returning the captured slot
// values. With no slots the goal must equal the template (case-insensitive).
func matchRouteTemplate(template string, slotCount int, goal string) ([]string, bool) {
	if template == "" {
		return nil, false
	}

	if slotCount == 0 {
		return nil, strings.EqualFold(template, goal)
	}

	var b strings.Builder

	b.WriteString("^")

	var slotOrder []int

	last := 0
	for _, loc := range routeSlotPattern.FindAllStringSubmatchIndex(template, -1) {
		number, err := strconv.Atoi(template[loc[0]+1 : loc[1]-1])
		if err != nil || number < 0 || number >= slotCount {
			return nil, false
		}

		slotOrder = append(slotOrder, number)

		b.WriteString(regexp.QuoteMeta(template[last:loc[0]]))
		b.WriteString("(.+?)")
		last = loc[1]
	}

	b.WriteString(regexp.QuoteMeta(template[last:]))
	b.WriteString("$")

	pattern, err := regexp.Compile(b.String())
	if err != nil {
		return nil, false
	}

	match := pattern.FindStringSubmatch(goal)
	if match == nil || len(match)-1 != slotCount || len(slotOrder) != slotCount {
		return nil, false
	}

	// Captured groups come back in template order; map them to slot numbers.
	values := make([]string, slotCount)
	filled := make([]bool, slotCount)

	for i, number := range slotOrder {
		values[number] = match[i+1]
		filled[number] = true
	}

	for _, ok := range filled {
		if !ok {
			return nil, false
		}
	}

	return values, true
}

// substituteSlots replaces step argument values that equal a recorded slot value
// with the value extracted for this replay.
func substituteSlots(args map[string]any, slotNames, values []string) map[string]any {
	if len(args) == 0 || len(slotNames) == 0 || len(values) != len(slotNames) {
		return args
	}

	out := make(map[string]any, len(args))
	for key, raw := range args {
		text, ok := raw.(string)
		if !ok {
			out[key] = raw

			continue
		}

		for i, name := range slotNames {
			if text == name {
				text = values[i]

				break
			}
		}

		out[key] = text
	}

	return out
}

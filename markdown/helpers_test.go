package markdown

import (
	"fmt"
	"strings"
)

// render writes regions one per line, as the kind and the quoted text, then
// the unterminated flag and the parts. Inner regions are indented under
// their region. A test compares these lines, so a failure shows text and not
// only offsets.
func render(text string, regions []Region) []string {
	var lines []string
	var walk func(regions []Region, depth int)
	walk = func(regions []Region, depth int) {
		for _, r := range regions {
			var b strings.Builder
			fmt.Fprintf(&b, "%s%s %q", strings.Repeat("  ", depth), r.Kind, text[r.Offset:r.Offset+r.Length])
			if r.Unterminated {
				b.WriteString(" unterminated")
			}
			for _, p := range r.Parts {
				fmt.Fprintf(&b, " %s=%q", p.Kind, text[p.Offset:p.Offset+p.Length])
			}
			lines = append(lines, b.String())
			walk(r.Inner, depth+1)
		}
	}
	walk(regions, 0)
	return lines
}

// renderRejected writes rejected candidates one per line.
func renderRejected(text string, rejected []Rejected) []string {
	var lines []string
	for _, r := range rejected {
		lines = append(lines, fmt.Sprintf("%s %q %s", r.Kind, text[r.Offset:r.Offset+r.Length], r.Reason))
	}
	return lines
}

// checkPartition returns an error unless regions cover the bytes from from
// to to exactly, in order, and every part and inner region is inside its
// region.
func checkPartition(regions []Region, from, to int) error {
	at := from
	for i, r := range regions {
		if r.Length < 1 {
			return fmt.Errorf("region %d (%s) has the length %d", i, r.Kind, r.Length)
		}
		if r.Offset != at {
			return fmt.Errorf("region %d (%s) starts at %d, want %d", i, r.Kind, r.Offset, at)
		}
		at = r.Offset + r.Length
		if at > to {
			return fmt.Errorf("region %d (%s) ends at %d, after %d", i, r.Kind, at, to)
		}
		if i > 0 && r.Kind == Prose && regions[i-1].Kind == Prose {
			return fmt.Errorf("regions %d and %d are both prose", i-1, i)
		}
		partAt := r.Offset
		var text *Part
		for j := range r.Parts {
			p := &r.Parts[j]
			if p.Length < 0 || p.Offset < partAt || p.Offset+p.Length > at {
				return fmt.Errorf("part %d (%s) of region %d (%s) is the range %d+%d, out of order or outside %d..%d",
					j, p.Kind, i, r.Kind, p.Offset, p.Length, partAt, at)
			}
			partAt = p.Offset + p.Length
			if p.Kind == PartText {
				text = p
			}
		}
		if len(r.Inner) > 0 {
			if text == nil {
				return fmt.Errorf("region %d (%s) has inner regions and no text part", i, r.Kind)
			}
			if err := checkPartition(r.Inner, text.Offset, text.Offset+text.Length); err != nil {
				return fmt.Errorf("inside region %d (%s): %w", i, r.Kind, err)
			}
		} else if text != nil && text.Length > 0 {
			return fmt.Errorf("region %d (%s) has a text part and no inner regions", i, r.Kind)
		}
	}
	if at != to {
		return fmt.Errorf("the regions end at %d, want %d", at, to)
	}
	return nil
}

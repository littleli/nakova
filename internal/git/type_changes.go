package git

// libgit2's TYPECHANGE records omit patch contents. Keep split native deltas
// for export, and combine their display metadata and hunks into one file view.
func combineTypeChanges(changes []Change) []Change {
	deleted := make(map[string]int)
	for i, c := range changes {
		if c.Status == 2 {
			deleted[c.Old.Path] = i
		}
	}
	replace := make(map[int]Change)
	skip := make(map[int]bool)
	for i, added := range changes {
		if added.Status != 1 {
			continue
		}
		j, ok := deleted[added.New.Path]
		if !ok {
			continue
		}
		removed := changes[j]
		if removed.Old.Mode&0170000 == added.New.Mode&0170000 {
			continue
		}
		merged := Change{Status: 8, Old: removed.Old, New: added.New, Binary: removed.Binary || added.Binary, Added: added.Added + removed.Added, Removed: added.Removed + removed.Removed}
		merged.Hunks = append(append([]Hunk{}, removed.Hunks...), added.Hunks...)
		replace[min(i, j)] = merged
		skip[max(i, j)] = true
	}
	var out []Change
	for i, c := range changes {
		if skip[i] {
			continue
		}
		if replacement, ok := replace[i]; ok {
			c = replacement
		}
		out = append(out, c)
	}
	return out
}

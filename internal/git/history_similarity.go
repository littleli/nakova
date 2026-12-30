package git

import "bytes"

// followSimilarity rejects line-signature matches whose copied byte content is
// below the requested 50%. Common boilerplate alone must not invent ancestry.
// It uses complete span values rather than Git's compact span hash table.
func (h *historyReader) followSimilarity(old, new nativeFile) (bool, error) {
	if old.ID == new.ID {
		return true, nil
	}
	if old.Mode&0170000 != 0100000 || new.Mode&0170000 != 0100000 {
		return false, nil
	}
	a, err := h.r.readBlob(h.ctx, h.repo, &old.ID)
	if err != nil {
		return false, err
	}
	b, err := h.r.readBlob(h.ctx, h.repo, &new.ID)
	if err != nil {
		return false, err
	}
	denominator := max(len(a.Data), len(b.Data))
	if denominator == 0 {
		return true, nil
	}
	left, err := h.followSpans(a)
	if err != nil {
		return false, err
	}
	right, err := h.followSpans(b)
	if err != nil {
		return false, err
	}
	copied := 0
	for span, n := range left {
		copied += min(n, right[span])
	}
	return copied*2 >= denominator, h.ctx.Err()
}

// Newlines and 64-byte boundaries delimit spans. Text normalizes CRLF before
// counting; binary content keeps all bytes. Maps and cancellation are bounded.
func (h *historyReader) followSpans(blob Blob) (map[string]int, error) {
	data := blob.Data
	if !blob.Binary && bytes.Contains(data, []byte("\r\n")) {
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	}
	counts := make(map[string]int)
	for start := 0; start < len(data); {
		if err := h.ctx.Err(); err != nil {
			return nil, err
		}
		end := min(start+64, len(data))
		if newline := bytes.IndexByte(data[start:end], '\n'); newline >= 0 {
			end = start + newline + 1
		}
		counts[string(data[start:end])] += end - start
		if len(counts) > MaxHistoryScan {
			return nil, ErrHistoryLimit
		}
		start = end
	}
	return counts, nil
}

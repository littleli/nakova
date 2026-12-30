package git

import (
	"container/heap"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unsafe"
)

const MaxHistoryScan = 100000
const MaxHistoryBytes = 64 << 20

var ErrHistoryQuery = errors.New("invalid history query")
var ErrHistoryLimit = fmt.Errorf("history scan limit exceeded: %w", ErrLimit)

type HistoryQuery struct {
	Revision, Path, SearchField, Search, Range string
	Follow                                     bool
	Offset, Limit                              int
}

func (q HistoryQuery) Validate() error { return validateHistory(q) }

type HistoryCommit struct {
	Commit
	Path     string // Path at this commit, including names before a rename.
	PathType int32  // Zero for deletions; never fabricate a file link.
}

type HistoryPage struct {
	Commits         []HistoryCommit
	Revision, Range string // Resolved endpoints for stable pagination.
	More, Shallow   bool
}

func historyOID(s string) oid {
	var id oid
	b, _ := hex.DecodeString(s)
	copy(id[:], b)
	return id
}

func validateHistory(q HistoryQuery) error {
	if len(q.Range) > 2048 || strings.ContainsRune(q.Range, 0) || strings.Contains(q.Range, "....") {
		return fmt.Errorf("%w: invalid revision range", ErrHistoryQuery)
	}
	if len(q.Revision) > 4096 || strings.ContainsRune(q.Revision, 0) {
		return fmt.Errorf("%w: invalid revision", ErrHistoryQuery)
	}
	if q.Limit < 1 || q.Limit > MaxCommits || q.Offset < 0 || q.Offset > MaxLogOffset {
		return fmt.Errorf("%w: invalid page bounds", ErrHistoryQuery)
	}
	if q.SearchField != "" && q.SearchField != "message" && q.SearchField != "author" && q.SearchField != "committer" {
		return fmt.Errorf("%w: choose message, author or committer", ErrHistoryQuery)
	}
	if len(q.Search) > 1024 || strings.ContainsRune(q.Search, 0) {
		return fmt.Errorf("%w: search must be at most 1024 bytes without NUL", ErrHistoryQuery)
	}
	if err := validatePath(q.Path); err != nil {
		return fmt.Errorf("%w: %v", ErrHistoryQuery, err)
	}
	if strings.HasSuffix(q.Path, "/") || strings.Contains(q.Path, "//") {
		return fmt.Errorf("%w: expected a literal relative tree path", ErrHistoryQuery)
	}
	if q.Follow && q.Path == "" {
		return fmt.Errorf("%w: following requires a single file path", ErrHistoryQuery)
	}
	return nil
}

// historyScope resolves both endpoints before walking. Range expressions are
// deliberately limited to A..B and A...B, with explicit nonempty endpoints.
func (r *Repository) historyScope(repo uintptr, q HistoryQuery) (tips, hide []oid, canonical string, err error) {
	resolve := func(rev string) (oid, error) {
		obj, err := r.resolveCommit(repo, rev)
		if err != nil {
			return oid{}, err
		}
		defer r.lib.a.objectFree(obj)
		return *r.lib.a.objectID(obj), nil
	}
	if q.Range == "" {
		if q.Revision == "" {
			q.Revision = "HEAD"
		}
		id, err := resolve(q.Revision)
		return []oid{id}, nil, "", err
	}
	separator := ".."
	if strings.Contains(q.Range, "...") {
		separator = "..."
	}
	parts := strings.Split(q.Range, separator)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.Contains(parts[0], "..") || strings.Contains(parts[1], "..") {
		return nil, nil, "", fmt.Errorf("%w: range must be A..B or A...B", ErrHistoryQuery)
	}
	left, err := resolve(parts[0])
	if err != nil {
		return nil, nil, "", err
	}
	right, err := resolve(parts[1])
	if err != nil {
		return nil, nil, "", err
	}
	canonical = oidString(&left) + separator + oidString(&right)
	if separator == ".." {
		return []oid{right}, []oid{left}, canonical, nil
	}
	var bases nativeOIDArray
	code := r.lib.a.mergeBases(&bases, repo, &left, &right)
	defer r.lib.a.oidArrayDispose(&bases)
	if code != -3 {
		if err := r.lib.check("find range merge bases", code); err != nil {
			return nil, nil, "", err
		}
		if bases.Count > MaxHistoryScan {
			return nil, nil, "", ErrHistoryLimit
		}
		hide = append(hide, unsafe.Slice(bases.IDs, int(bases.Count))...)
	}
	return []oid{left, right}, hide, canonical, nil
}

type historyReader struct {
	r         *Repository
	ctx       context.Context
	repo, odb uintptr
	commits   map[string]Commit
	states    map[string]historyState
	bytes     int
}
type historyState struct {
	ID   string
	Mode uint32
	Type int32
}

func (h *historyReader) commit(id string) (Commit, error) {
	if err := h.ctx.Err(); err != nil {
		return Commit{}, err
	}
	if c, ok := h.commits[id]; ok {
		return c, nil
	}
	if len(h.commits) >= MaxHistoryScan {
		return Commit{}, ErrHistoryLimit
	}
	a := &h.r.lib.a
	oid := historyOID(id)
	var size uintptr
	var kind int32
	if err := h.r.lib.check("read history header", a.odbReadHeader(&size, &kind, h.odb, &oid)); err != nil {
		return Commit{}, err
	}
	if size > 1<<20 || h.bytes+int(size) > MaxHistoryBytes {
		return Commit{}, ErrHistoryLimit
	}
	var obj uintptr
	if err := h.r.lib.check("read history commit", a.commitLookup(&obj, h.repo, &oid)); err != nil {
		return Commit{}, err
	}
	c := h.r.copyCommit(obj)
	a.objectFree(obj)
	h.bytes += int(size)
	h.commits[id] = c
	return c, nil
}

func (h *historyReader) state(id, p string) (historyState, error) {
	key := id + "\x00" + p
	if v, ok := h.states[key]; ok {
		return v, nil
	}
	if err := h.ctx.Err(); err != nil {
		return historyState{}, err
	}
	if len(h.states) >= MaxHistoryScan*2 {
		return historyState{}, ErrHistoryLimit
	}
	if h.bytes+len(key)+64 > MaxHistoryBytes {
		return historyState{}, ErrHistoryLimit
	}
	h.bytes += len(key) + 64
	if _, err := h.commit(id); err != nil {
		return historyState{}, err
	}
	tree, err := h.r.tree(h.repo, id)
	if err != nil {
		return historyState{}, err
	}
	a := &h.r.lib.a
	defer a.objectFree(tree)
	var entry uintptr
	code := a.treeEntryByPath(&entry, tree, p)
	if code == -3 {
		h.states[key] = historyState{}
		return historyState{}, nil
	}
	if err := h.r.lib.check("lookup history path", code); err != nil {
		return historyState{}, err
	}
	defer a.treeEntryFree(entry)
	v := historyState{oidString(a.treeEntryID(entry)), a.treeEntryMode(entry), a.treeEntryType(entry)}
	h.states[key] = v
	return v, nil
}

func historyMatches(c Commit, q HistoryQuery) bool {
	if q.Search == "" {
		return true
	}
	value := c.Message
	if q.SearchField == "author" {
		value = c.Author.Name + " <" + c.Author.Email + ">"
	}
	if q.SearchField == "committer" {
		value = c.Committer.Name + " <" + c.Committer.Email + ">"
	}
	return strings.Contains(strings.ToLower(value), strings.ToLower(q.Search))
}

// History applies range exclusions before pagination, and path simplification
// before search. Paths are literal Git tree paths, not wildcard pathspecs.
// Native handles and graph data are confined to this operation.
func (r *Repository) History(ctx context.Context, q HistoryQuery) (HistoryPage, error) {
	var out HistoryPage
	if err := validateHistory(q); err != nil {
		return out, err
	}
	err := r.withRepo(ctx, func(repo uintptr) error {
		a := &r.lib.a
		tips, hide, canonical, err := r.historyScope(repo, q)
		if err != nil {
			return err
		}
		out.Revision, out.Range = oidString(&tips[len(tips)-1]), canonical
		var walk, odb uintptr
		if err := r.lib.check("create history walk", a.revwalkNew(&walk, repo)); err != nil {
			return err
		}
		defer a.revwalkFree(walk)
		if err := r.lib.check("sort history walk", a.revwalkSorting(walk, 1|2)); err != nil {
			return err
		}
		for i := range tips {
			if err := r.lib.check("push history tip", a.revwalkPush(walk, &tips[i])); err != nil {
				return err
			}
		}
		for i := range hide {
			if err := r.lib.check("exclude history base", a.revwalkHide(walk, &hide[i])); err != nil {
				return err
			}
		}
		if err := r.lib.check("open history database", a.repoODB(&odb, repo)); err != nil {
			return err
		}
		defer a.odbFree(odb)
		h := historyReader{r: r, ctx: ctx, repo: repo, odb: odb, commits: make(map[string]Commit), states: make(map[string]historyState)}
		matched := 0
		accept := func(c HistoryCommit) bool {
			out.Shallow = out.Shallow || c.Shallow
			if !historyMatches(c.Commit, q) {
				return true
			}
			matched++
			if matched <= q.Offset {
				return true
			}
			if len(out.Commits) == q.Limit {
				out.More = true
				return false
			}
			out.Commits = append(out.Commits, c)
			return true
		}
		eligible := make(map[string]int)
		followPath := q.Path
		if q.Follow {
			for _, tip := range tips {
				state, err := h.state(oidString(&tip), q.Path)
				if err != nil {
					return err
				}
				if state.Type != 0 && state.Type != 3 {
					return fmt.Errorf("%w: rename following accepts a single file", ErrHistoryQuery)
				}
			}
		}
		for scanned := 0; ; scanned++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			var id oid
			code := a.revwalkNext(&id, walk)
			if code == iterOver {
				break
			}
			if err := r.lib.check("advance history walk", code); err != nil {
				return err
			}
			if scanned >= MaxHistoryScan {
				return ErrHistoryLimit
			}
			key := oidString(&id)
			if q.Path != "" && !q.Follow {
				eligible[key] = scanned
				continue
			}
			c, err := h.commit(key)
			if err != nil {
				return err
			}
			row := HistoryCommit{Commit: c}
			if q.Follow {
				out.Shallow = out.Shallow || c.Shallow
				// Git applies grep/identity selection before --follow's mutable
				// filename transition. A filtered-out rename does not move it.
				if !historyMatches(c, q) {
					continue
				}
				var show bool
				row, followPath, show, err = h.followCommit(c, followPath)
				if err != nil {
					return err
				}
				out.Shallow = out.Shallow || c.Shallow
				if !show {
					continue
				}
			}
			if !accept(row) {
				return nil
			}
		}
		if q.Path == "" || q.Follow {
			return nil
		}
		rows, shallow, err := h.pathHistory(tips, eligible, q)
		if err != nil {
			return err
		}
		out.Shallow = shallow
		for _, row := range rows {
			if !accept(row) {
				break
			}
		}
		return nil
	})
	return out, err
}

// Git's --follow carries one filename through the date-ordered walk. It does
// not independently infer a different path across each merge edge. Advancing
// the filename happens after search but before pagination, including skipped
// matching rows on earlier pages.
func (h *historyReader) followCommit(c Commit, p string) (HistoryCommit, string, bool, error) {
	current, err := h.state(c.ID, p)
	row := HistoryCommit{c, p, current.Type}
	if err != nil {
		return row, p, false, err
	}
	parents := c.Parents
	if c.Shallow {
		parents = nil
	}
	if len(parents) > 1 {
		return row, p, false, nil
	}
	if len(parents) == 0 {
		return row, p, current.ID != "", nil
	}
	previous, err := h.state(parents[0], p)
	if err != nil {
		return row, p, false, err
	}
	if previous == current {
		return row, p, false, nil
	}
	old, err := h.followRename(parents[0], c.ID, p)
	if old != "" {
		return row, old, true, err
	}
	return row, p, true, err
}

type historyNode struct {
	row      HistoryCommit
	parents  []string
	show     bool
	rank     int
	children int
}

// pathHistory prunes other merge parents when one parent is TREESAME, rather
// than merely filtering a whole-repository walk for changed tree entries.
func (h *historyReader) pathHistory(tips []oid, eligible map[string]int, q HistoryQuery) ([]HistoryCommit, bool, error) {
	type edge struct{ id, path string }
	var pending []edge
	for _, id := range tips {
		pending = append(pending, edge{oidString(&id), q.Path})
	}
	nodes := make(map[string]*historyNode)
	shallow := false
	for len(pending) > 0 {
		e := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		rank, ok := eligible[e.id]
		if !ok {
			continue
		}
		key := e.id + "\x00" + e.path
		if nodes[key] != nil {
			continue
		}
		if len(nodes) >= MaxHistoryScan {
			return nil, false, ErrHistoryLimit
		}
		c, err := h.commit(e.id)
		if err != nil {
			return nil, false, err
		}
		state, err := h.state(e.id, e.path)
		if err != nil {
			return nil, false, err
		}
		n := &historyNode{row: HistoryCommit{c, e.path, state.Type}, show: state.ID != "", rank: rank}
		nodes[key] = n
		parents := c.Parents
		if c.Shallow {
			parents = nil
			shallow = true
		}
		var candidates []edge
		for _, parent := range parents {
			previous, err := h.state(parent, e.path)
			if err != nil {
				return nil, false, err
			}
			if previous == state {
				n.show = false
				candidates = []edge{{parent, e.path}}
				break
			}
			n.show = true
			candidates = append(candidates, edge{parent, e.path})
		}
		for _, parent := range candidates {
			if _, ok := eligible[parent.id]; !ok {
				continue
			}
			n.parents = append(n.parents, parent.id+"\x00"+parent.path)
			pending = append(pending, parent)
		}
	}
	// Sort the selected DAG using child counts and committer dates. Unshown
	// nodes still transmit ancestry; search never changes the graph.
	for _, n := range nodes {
		for _, p := range n.parents {
			nodes[p].children++
		}
	}
	var ready historyHeap
	for key, n := range nodes {
		if n.children == 0 {
			heap.Push(&ready, historyHeapItem{key, n})
		}
	}
	var out []HistoryCommit
	seen := make(map[string]bool)
	for ready.Len() > 0 {
		if err := h.ctx.Err(); err != nil {
			return nil, false, err
		}
		item := heap.Pop(&ready).(historyHeapItem)
		n := item.node
		if n.show && !seen[n.row.ID] {
			out = append(out, n.row)
			seen[n.row.ID] = true
		}
		for _, p := range n.parents {
			parent := nodes[p]
			parent.children--
			if parent.children == 0 {
				heap.Push(&ready, historyHeapItem{p, parent})
			}
		}
	}
	return out, shallow, nil
}

type historyHeapItem struct {
	key  string
	node *historyNode
}
type historyHeap []historyHeapItem

func (h historyHeap) Len() int { return len(h) }
func (h historyHeap) Less(i, j int) bool {
	a, b := h[i].node, h[j].node
	if a.row.Committer.UnixSeconds != b.row.Committer.UnixSeconds {
		return a.row.Committer.UnixSeconds > b.row.Committer.UnixSeconds
	}
	if a.rank != b.rank {
		return a.rank < b.rank
	}
	return h[i].key < h[j].key
}
func (h historyHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *historyHeap) Push(x any)   { *h = append(*h, x.(historyHeapItem)) }
func (h *historyHeap) Pop() any     { old := *h; n := len(old); x := old[n-1]; *h = old[:n-1]; return x }

// followRename only needs file deltas, never text hunks. Similarity detection is
// bounded independently of rendered diff behavior, which retains exact renames.
func (h *historyReader) followRename(oldID, newID, p string) (string, error) {
	old, err := h.findHistoryRename(oldID, newID, p, false)
	if old != "" || err != nil {
		return old, err
	}
	// Git --follow also traces copied additions from unchanged source files.
	return h.findHistoryRename(oldID, newID, p, true)
}

func (h *historyReader) findHistoryRename(oldID, newID, p string, copies bool) (string, error) {
	current, err := h.state(newID, p)
	if err != nil || current.Type != 3 {
		return "", err
	}
	previous, err := h.state(oldID, p)
	if err != nil || previous.ID != "" {
		return "", err
	}
	initCallbacks()
	a := &h.r.lib.a
	oldTree, err := h.r.tree(h.repo, oldID)
	if err != nil {
		return "", err
	}
	defer a.objectFree(oldTree)
	newTree, err := h.r.tree(h.repo, newID)
	if err != nil {
		return "", err
	}
	defer a.objectFree(newTree)
	s := &diffState{ctx: h.ctx}
	{
		var targetSize uintptr
		var kind int32
		id := historyOID(current.ID)
		if err := h.r.lib.check("read follow target", a.odbReadHeader(&targetSize, &kind, h.odb, &id)); err != nil {
			return "", err
		}
		if targetSize > MaxBlobBytes {
			return "", ErrHistoryLimit
		}
		var total uintptr
		scanned := 0
		sizes := make(map[oid]uintptr)
		readSize := func(f nativeFile) (uintptr, error) {
			if size, ok := sizes[f.ID]; ok {
				return size, nil
			}
			var size uintptr
			var kind int32
			if err := h.r.lib.check("read follow candidate", a.odbReadHeader(&size, &kind, h.odb, &f.ID)); err != nil {
				return 0, err
			}
			sizes[f.ID] = size
			return size, nil
		}
		retained := make(map[oid]bool)
		s.include = func(d *nativeDelta) (bool, error) {
			scanned++
			if scanned > MaxEntries {
				return false, ErrHistoryLimit
			}
			if !copies {
				if d.Status != 1 && d.Status != 2 {
					return false, nil
				}
				file, factor := d.Old, uintptr(2)
				if d.Status == 1 {
					file, factor = d.New, 4
				}
				if uint32(file.Mode)&0170000 != current.Mode&0170000 {
					return false, nil
				}
				size, err := readSize(file)
				if err != nil {
					return false, err
				}
				// An oversized, unrelated destination/source cannot compete for
				// a viable source at this target's 50% similarity threshold.
				if size > MaxBlobBytes && size > targetSize*factor {
					return false, nil
				}
			} else if target := d.Status == 1 && cstring(d.New.Path) == p; !target {
				if d.Status != 0 && d.Status != 2 && d.Status != 3 {
					return false, nil
				}
				if uint32(d.Old.Mode)&0170000 != current.Mode&0170000 {
					return false, nil
				}
				size, err := readSize(d.Old)
				if err != nil {
					return false, err
				}
				// No candidate outside this size ratio can reach 50% similarity.
				if size > targetSize*2 || size*2 < targetSize {
					return false, nil
				}
			}
			for _, f := range []nativeFile{d.Old, d.New} {
				if f.ID == (oid{}) {
					continue
				}
				if mode := f.Mode & 0170000; mode != 0100000 && mode != 0120000 {
					continue
				}
				size, err := readSize(f)
				if err != nil {
					return false, err
				}
				if size > MaxBlobBytes {
					return false, ErrHistoryLimit
				}
				if !retained[f.ID] {
					total += size
					retained[f.ID] = true
				}
				if total > MaxHistoryBytes {
					return false, ErrHistoryLimit
				}
			}
			return true, nil
		}
	}
	payload := uintptr(nextPayload.Add(1))
	diffStates.Store(payload, s)
	defer diffStates.Delete(payload)
	var opts nativeDiffOptions
	if err := h.r.lib.check("initialize history diff", a.diffOptionsInit(&opts, 1)); err != nil {
		return "", err
	}
	opts.MaxSize = MaxBlobBytes
	opts.Flags |= 1 << 13
	if copies {
		opts.Flags |= 1 << 5
	} // GIT_DIFF_INCLUDE_UNMODIFIED
	opts.Notify, opts.Progress, opts.Payload = callbacks.notify, callbacks.progress, payload
	var diff uintptr
	code := a.diffTrees(&diff, h.repo, oldTree, newTree, &opts)
	if diff != 0 {
		defer a.diffFree(diff)
	}
	if s.err != nil {
		return "", s.err
	}
	if err := h.r.lib.check("compare rename trees", code); err != nil {
		return "", err
	}
	var find nativeFindOptions
	if err := h.r.lib.check("initialize history rename options", a.diffFindOptionsInit(&find, 1)); err != nil {
		return "", err
	}
	find.Flags = 1
	if copies {
		find.Flags |= 4 | 8
		find.CopyThreshold = 50
	}
	find.RenameThreshold = 50
	find.RenameLimit = 200
	if err := h.ctx.Err(); err != nil {
		return "", err
	}
	if err := h.r.lib.check("follow renames", a.diffFindSimilar(diff, &find)); err != nil {
		return "", err
	}
	// Deterministic output if a malformed/ambiguous tree presents duplicates.
	var candidates []string
	for i := uintptr(0); i < a.diffNumDeltas(diff); i++ {
		d := a.diffGetDelta(diff, i)
		if (d.Status == 4 || d.Status == 5) && cstring(d.New.Path) == p {
			if copies {
				ok, err := h.followSimilarity(d.Old, d.New)
				if err != nil {
					return "", err
				}
				if !ok {
					continue
				}
			}
			candidates = append(candidates, cstring(d.Old.Path))
		}
	}
	sort.Strings(candidates)
	if len(candidates) > 0 {
		return candidates[0], h.ctx.Err()
	}
	return "", h.ctx.Err()
}

package transcript

// This file picks the live branch of an edited Claude conversation, the way CodeCLI's
// dropSupersededPromptBranches and resolveResumePath do, from the hashes held in the index.

func (ix *Index) isDead(i int) bool {
	return i>>6 < len(ix.dead) && ix.dead[i>>6]&(1<<(uint(i)&63)) != 0
}

func (ix *Index) markDead(i int) {
	if need := (len(ix.rows) + 63) >> 6; len(ix.dead) < need {
		ix.dead = append(ix.dead, make([]uint64, need-len(ix.dead))...)
	}
	ix.dead[i>>6] |= 1 << (uint(i) & 63)
}

// finalize computes the abandoned rows and the message total. Callers hold ix.mu.
func (ix *Index) finalize() {
	if ix.finalOK {
		return
	}
	for i := range ix.dead {
		ix.dead[i] = 0
	}
	if ix.provider == ProviderClaude {
		ix.dropSupersededPromptBranches()
	}
	ix.total = 0
	for i := range ix.rows {
		if ix.rows[i].msgs > 0 && !ix.isDead(i) {
			ix.total += int(ix.rows[i].msgs)
		}
	}
	ix.finalOK = true
}

// parentOf is the row's parent with progress rows skipped over, as the CLI links rows.
func parentOf(parent uint64, progress map[uint64]uint64) uint64 {
	if parent != 0 {
		if p, ok := progress[parent]; ok {
			return p
		}
	}
	return parent
}

// resolveResumePath returns the set of rows on the chain the next `claude --resume` replays.
func (ix *Index) resolveResumePath() map[int]bool {
	conv := make(map[uint64]int)
	progress := make(map[uint64]uint64)
	newest := -1
	var stamped uint64
	explicit := false
	for i := range ix.rows {
		r := &ix.rows[i]
		switch r.kind {
		case rkProgress:
			progress[r.a] = parentOf(r.b, progress)
		case rkConv:
			if r.a == 0 {
				continue
			}
			conv[r.a] = i
			if r.flags&fSidechain == 0 {
				newest = i
				explicit = false
			}
			if r.flags&fCompactBoundary != 0 {
				stamped, explicit = 0, false
			}
		case rkLastPrompt:
			explicit = r.flags&fExplicit != 0 || (explicit && r.b == stamped)
			stamped = r.b
		}
	}
	chainFrom := func(leaf int) []int {
		var chain []int
		seen := map[int]bool{}
		cur := leaf
		for cur >= 0 && !seen[cur] {
			seen[cur] = true
			chain = append(chain, cur)
			p := parentOf(ix.rows[cur].b, progress)
			next, ok := conv[p]
			if p == 0 || !ok {
				break
			}
			cur = next
		}
		return chain
	}
	leaf := -1
	if i, ok := conv[stamped]; stamped != 0 && ok {
		leaf = i
	}
	if leaf >= 0 && !explicit && newest >= 0 && newest != leaf {
		for _, c := range chainFrom(newest) {
			if c == leaf {
				leaf = newest
				break
			}
		}
	}
	if leaf < 0 {
		leaf = newest
	}
	out := map[int]bool{}
	if leaf >= 0 {
		for _, c := range chainFrom(leaf) {
			out[c] = true
		}
	}
	return out
}

// dropSupersededPromptBranches marks the rows of prompts the next resume will not replay. Only
// sibling prompts are treated as a fork: parallel tool calls branch too and must stay.
func (ix *Index) dropSupersededPromptBranches() {
	siblings := make(map[uint64][]int)
	for i := range ix.rows {
		r := &ix.rows[i]
		if r.kind == rkConv && r.b != 0 && r.flags&fUserPrompt != 0 {
			siblings[r.b] = append(siblings[r.b], i)
		}
	}
	var forks [][]int
	for _, s := range siblings {
		if len(s) > 1 {
			forks = append(forks, s)
		}
	}
	if len(forks) == 0 {
		return
	}
	resume := ix.resolveResumePath()

	// The newest row of each row's subtree: one backward pass hands every row's position to its parent.
	var newest map[uint64]int
	newestOf := func(i int) int {
		if newest == nil {
			newest = make(map[uint64]int)
			for j := len(ix.rows) - 1; j >= 0; j-- {
				r := &ix.rows[j]
				if r.kind != rkConv || r.a == 0 {
					continue
				}
				n, ok := newest[r.a]
				if !ok {
					n = j
					newest[r.a] = n
				}
				if r.b != 0 {
					if cur, ok := newest[r.b]; !ok || cur < n {
						newest[r.b] = n
					}
				}
			}
		}
		if a := ix.rows[i].a; a != 0 {
			if n, ok := newest[a]; ok {
				return n
			}
		}
		return -1
	}

	abandoned := make(map[uint64]bool)
	for _, sib := range forks {
		live := -1
		for _, i := range sib {
			if resume[i] {
				live = i
				break
			}
		}
		if live < 0 {
			live = sib[0]
			for _, i := range sib {
				if newestOf(i) > newestOf(live) {
					live = i
				}
			}
		}
		for _, i := range sib {
			if i != live && ix.rows[i].a != 0 {
				abandoned[ix.rows[i].a] = true
				ix.markDead(i)
			}
		}
	}
	if len(abandoned) == 0 {
		return
	}
	// A child is always written after its parent: one forward pass spreads it over the subtrees.
	for i := range ix.rows {
		r := &ix.rows[i]
		if r.kind == rkConv && r.b != 0 && r.a != 0 && abandoned[r.b] {
			abandoned[r.a] = true
			ix.markDead(i)
		}
	}
}

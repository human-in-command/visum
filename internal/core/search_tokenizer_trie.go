package core

import "slices"

type unigramNode struct {
	first int
	token uint32
	count uint16
	label byte
}

type unigramTrie []unigramNode

// Links and terminals use ID + 1 so zero means no piece, even when ID 0 is in the vocabulary.
func buildUnigramTrie(entries []vocabEntry, next []uint32, head uint32) unigramTrie {
	type group struct {
		node, depth int
		head        uint32
	}
	if head == 0 {
		return unigramTrie{{}}
	}
	trie := make(unigramTrie, 1, 1+len(entries)*4)
	pending := []group{{head: head}}
	var heads [256]uint32
	var children [256]unigramNode
	var labels [256]byte
	for len(pending) > 0 {
		g := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if next[g.head-1] == 0 {
			trie = trie.appendSuffix(g.node, entries[g.head-1].piece[g.depth:], g.head)
			continue
		}
		keys := labels[:0]
		for link := g.head; link != 0; {
			id := link - 1
			link = next[id]
			entry := entries[id]
			b := entry.piece[g.depth]
			child := &children[b]
			if child.token == 0 && heads[b] == 0 {
				keys = append(keys, b)
				child.label = b
			}
			if len(entry.piece) == g.depth+1 {
				if child.token == 0 || betterUnigram(entries, id, child.token-1) {
					child.token = id + 1
				}
			} else {
				next[id] = heads[b]
				heads[b] = id + 1
			}
		}
		trie[g.node].first = len(trie)
		trie[g.node].count = uint16(len(keys))
		slices.Sort(keys)
		for _, b := range keys {
			if heads[b] != 0 {
				pending = append(pending, group{len(trie), g.depth + 1, heads[b]})
				heads[b] = 0
			}
			trie = append(trie, children[b])
			children[b] = unigramNode{}
		}
	}
	return trie
}

func betterUnigram(entries []vocabEntry, id, other uint32) bool {
	score, best := entries[id].score, entries[other].score
	return score > best || (score == best && id < other)
}

func (trie unigramTrie) appendSuffix(parent int, suffix string, token uint32) unigramTrie {
	for i := 0; i < len(suffix); i++ {
		trie[parent].first = len(trie)
		trie[parent].count = 1
		parent = len(trie)
		trie = append(trie, unigramNode{label: suffix[i]})
	}
	trie[parent].token = token
	return trie
}

func (trie unigramTrie) child(parent int, b byte) int {
	node := trie[parent]
	lo, hi := node.first, node.first+int(node.count)
	for lo < hi {
		mid := lo + (hi-lo)/2
		switch {
		case trie[mid].label < b:
			lo = mid + 1
		case trie[mid].label > b:
			hi = mid
		default:
			return mid
		}
	}
	return -1
}

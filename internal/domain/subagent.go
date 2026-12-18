package domain

import "errors"

const (
	// NativeSubagentMaxDepth is the maximum allowed depth from a root session
	// (root=0, child=1, grandchild=2).
	NativeSubagentMaxDepth = 2
	// NativeSubagentMaxActive is the maximum concurrent active descendants per
	// root session tree.
	NativeSubagentMaxActive = 4
	// NativeSubagentMaxDepthHardLimit bounds any future configurable depth cap.
	NativeSubagentMaxDepthHardLimit = 4
)

var (
	ErrSubagentCycle         = errors.New("subagent parent cycle detected")
	ErrSubagentMissingParent = errors.New("subagent parent not found")
)

// SubagentDepthAllows reports whether conversation may spawn a child subagent.
// Both Parent and Depth are validated to reject corrupt or partially populated
// journals.
func SubagentDepthAllows(conversation Conversation) bool {
	if conversation.Parent == "" {
		return conversation.Depth == 0
	}
	return conversation.Depth >= 1 && conversation.Depth < NativeSubagentMaxDepth
}

// ResolveParentChainRoot walks Parent pointers via load(id) -> (parentID, found, err)
// and returns the root ID of the tree, rejecting cycles and dangling parents.
func ResolveParentChainRoot(id string, load func(string) (string, bool, error), maxSteps int) (string, error) {
	if id == "" {
		return "", ErrSubagentMissingParent
	}
	if maxSteps <= 0 {
		maxSteps = 16
	}
	visited := make(map[string]bool, 4)
	cur := id
	for step := 0; step <= maxSteps; step++ {
		if visited[cur] {
			return "", ErrSubagentCycle
		}
		visited[cur] = true
		parent, ok, err := load(cur)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", ErrSubagentMissingParent
		}
		if parent == "" {
			return cur, nil
		}
		cur = parent
	}
	return "", ErrSubagentCycle
}

// subagentAdjectives and subagentNouns provide memorable, unambiguous lowercase
// English words for subagent identifiers so LLMs can copy them reliably without
// alphanumeric transcription errors.
var subagentAdjectives = [...]string{
	"agile", "amber", "alpine", "azure", "bold", "brass", "breezy", "bright",
	"brisk", "bronze", "calm", "candid", "cedar", "civic", "clean", "clear",
	"clever", "cobalt", "cool", "copper", "coral", "cozy", "crisp", "dapper",
	"deep", "deft", "dense", "eager", "early", "earthy", "easy", "even",
	"fair", "fast", "fern", "fine", "firm", "fleet", "fluent", "fond",
	"fresh", "frosty", "gentle", "gilded", "glad", "glossy", "golden", "good",
	"grand", "green", "hale", "happy", "hardy", "hazel", "honey", "humble",
	"icy", "indigo", "ivory", "jade", "jaunty", "jolly", "keen", "kind",
	"lively", "lofty", "loyal", "lucid", "lucky", "lush", "marble", "mellow",
	"merry", "mighty", "mild", "mint", "misty", "modern", "modest", "mossy",
	"neat", "nimble", "noble", "nordic", "ochre", "olive", "open", "opal",
	"peach", "pearl", "peppy", "pine", "placid", "plain", "plucky", "plush",
	"poised", "polite", "prime", "prompt", "proud", "pure", "quartz", "quick",
	"quiet", "rapid", "ready", "regal", "rich", "robust", "rosy", "ruby",
	"rustic", "sage", "sandy", "scarlet", "serene", "sharp", "shiny", "silky",
	"silver", "simple", "sleek", "smart", "smooth", "snappy", "snowy", "soft",
	"solar", "solid", "sonic", "sound", "spry", "stable", "steady", "steel",
	"stout", "sunny", "super", "sure", "sweet", "swift", "tame", "teal",
	"tender", "tidy", "timely", "topaz", "true", "upbeat", "velvet", "vivid",
	"warm", "wary", "wise", "witty", "young", "zesty",
}

var subagentNouns = [...]string{
	"acorn", "alder", "anchor", "anvil", "arch", "aspen", "atlas", "aurora",
	"badger", "bamboo", "banyan", "barrow", "basalt", "beacon", "beaver", "beech",
	"beetle", "berry", "birch", "bison", "bloom", "bobcat", "bough", "breeze",
	"bridge", "brook", "cairn", "canary", "canopy", "canyon", "cavern", "chisel",
	"cinder", "citadel", "cliff", "clover", "comet", "compass", "condor", "cougar",
	"crane", "creek", "crest", "cricket", "crow", "cypress", "dagger", "dawn",
	"delta", "dolphin", "dove", "drake", "dune", "eagle", "echo", "egret",
	"elder", "elk", "elm", "ember", "ermine", "falcon", "fawn", "ferret",
	"finch", "fjord", "flame", "flint", "forest", "fox", "gale", "garden",
	"garnet", "gazelle", "gecko", "geyser", "gibbon", "glade", "glider", "gopher",
	"granite", "grove", "gull", "harbor", "hare", "hawk", "hearth", "heath",
	"heron", "hill", "hornet", "hound", "ibex", "ibis", "iguana", "island",
	"jackal", "jaguar", "jasper", "jay", "juniper", "kestrel", "kettle", "kinglet",
	"kite", "kiwi", "koala", "lagoon", "larch", "lark", "laurel", "ledge",
	"lemur", "leopard", "lichen", "lilac", "linden", "linnet", "lion", "lizard",
	"llama", "locust", "lotus", "lynx", "magpie", "mallard", "manta", "maple",
	"marmot", "marsh", "marten", "meadow", "merlin", "mesa", "meteor", "mink",
	"minnow", "monarch", "moose", "moth", "mullet", "narwhal", "nebula", "newt",
	"oak", "oasis", "ocelot", "orbit", "orchid", "oriole", "osprey", "otter",
	"owl", "panda", "panther", "parrot", "pebble", "pelican", "penguin", "perch",
	"petal", "petrel", "pheasant", "pigeon", "pika", "pillar", "pipit", "planet",
	"plover", "poplar", "porpoise", "prairie", "prism", "puffin", "puma", "quail",
	"quiver", "rabbit", "raccoon", "ram", "raptor", "raven", "reef", "ridge",
	"river", "robin", "rowan", "salmon", "sander", "seal", "sequoia", "serval",
	"shrike", "sierra", "skylark", "slate", "sloth", "sparrow", "spider", "spruce",
	"squid", "stag", "star", "stoat", "stork", "stream", "summit", "sunbeam",
	"swallow", "swan", "swiftlet", "tapir", "tern", "thistle", "thrush", "tiger",
	"timber", "toucan", "trail", "trout", "tulip", "turtle", "valley", "verge",
	"vortex", "walrus", "warbler", "weasel", "whale", "willow", "wombat", "wren",
	"yak", "zebra", "zephyr",
}

// SubagentWordCounts returns the sizes of the adjective and noun word lists.
func SubagentWordCounts() (adjectives, nouns int) {
	return len(subagentAdjectives), len(subagentNouns)
}

func positiveMod(v, n int) int {
	r := v % n
	if r < 0 {
		r += n
	}
	return r
}

// SubagentNameAt returns a deterministic two-word subagent name for the given indices.
func SubagentNameAt(adjIdx, nounIdx int) string {
	a := positiveMod(adjIdx, len(subagentAdjectives))
	n := positiveMod(nounIdx, len(subagentNouns))
	return subagentAdjectives[a] + "-" + subagentNouns[n]
}

// SubagentTripleNameAt returns a deterministic three-word subagent name with
// two distinct adjectives followed by a noun.
func SubagentTripleNameAt(adj1Idx, adj2Idx, nounIdx int) string {
	na := len(subagentAdjectives)
	a1 := positiveMod(adj1Idx, na)
	a2 := positiveMod(adj2Idx, na)
	if a2 == a1 {
		a2 = (a1 + 1) % na
	}
	n := positiveMod(nounIdx, len(subagentNouns))
	return subagentAdjectives[a1] + "-" + subagentAdjectives[a2] + "-" + subagentNouns[n]
}

// IsWordSubagentName reports whether id is composed of at least two lowercase
// ASCII alphabetic words separated by single hyphens (no digits or symbols).
func IsWordSubagentName(id string) bool {
	if len(id) < 3 {
		return false
	}
	words := 1
	wordLen := 0
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c >= 'a' && c <= 'z' {
			wordLen++
			continue
		}
		if c == '-' {
			if wordLen == 0 {
				return false
			}
			words++
			wordLen = 0
			continue
		}
		return false
	}
	return wordLen > 0 && words >= 2
}

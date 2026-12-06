package projects

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
)

// Word lists for random workspace names (jean-core/src/projects/names.rs).
var workspaceAdjectives = []string{
	"swift", "quiet", "bright", "fuzzy", "gentle", "bold", "calm", "eager", "fancy", "grand",
	"happy", "jolly", "keen", "lively", "merry", "noble", "proud", "quick", "rapid", "sharp",
	"smart", "snowy", "sunny", "sweet", "vivid", "warm", "wise", "young", "zesty", "agile",
	"brave", "clever", "daring", "epic", "fair", "golden", "honest", "iconic", "jade", "kindly",
	"loyal", "mighty", "neat", "open", "prime", "royal", "solid", "tidy", "ultra", "vital",
	"amber", "azure", "brisk", "coral", "crisp", "dusty", "elfin", "fiery", "fleet", "frosty",
	"gleam", "gusty", "hazy", "icy", "ivory", "jasper", "lunar", "maple", "misty", "mossy",
	"oaken", "opal", "peach", "plush", "polar", "rosy", "rusty", "sage", "sandy", "silky", "smoky",
	"spry", "stark", "steel", "stony", "stormy", "tawny", "terra", "vast", "velvet", "wild",
	"windy", "woody", "ashen", "cedar", "chalk", "dawn", "dusk", "ember", "frost", "gilt", "hazel",
	"honey", "indigo", "lemon", "lilac", "mint", "onyx", "pearl", "plum", "quartz", "ruby",
	"slate", "stone", "thorn", "topaz", "tulip", "umber", "zinc", "birch",
}

var workspaceAnimals = []string{
	"tiger", "falcon", "otter", "eagle", "wolf", "bear", "lion", "hawk", "fox", "deer", "owl",
	"swan", "crane", "whale", "shark", "raven", "heron", "finch", "robin", "wren", "hound",
	"horse", "moose", "bison", "panda", "koala", "lemur", "sloth", "gecko", "viper", "cobra",
	"python", "salmon", "trout", "bass", "perch", "carp", "tuna", "squid", "crab", "seal",
	"walrus", "orca", "dolphin", "pelican", "parrot", "toucan", "condor", "osprey", "badger",
	"alpaca", "bobcat", "camel", "cheetah", "clam", "corgi", "coyote", "dingo", "dove", "drake",
	"egret", "elk", "ferret", "flamingo", "gannet", "gazelle", "gibbon", "goose", "grouse", "gull",
	"ibis", "iguana", "impala", "jackal", "jaguar", "kite", "lark", "linnet", "llama", "locust",
	"lynx", "macaw", "marten", "mink", "moth", "myna", "newt", "okapi", "oriole", "panther",
	"pigeon", "puffin", "quail", "rabbit", "raccoon", "ram", "shrike", "skunk", "snipe", "spider",
	"stork", "swift", "tern", "thrush", "toad", "turtle", "urchin", "wasp", "weasel", "yak",
	"zebra", "beetle", "mantis", "mole", "pika", "rook", "wombat", "starling",
}

// IsGeneratedWorkspaceName reports whether name came from GenerateWorkspaceName,
// with or without a numeric suffix ("fuzzy-tiger", "fuzzy-tiger-42").
func IsGeneratedWorkspaceName(name string) bool {
	parts := strings.Split(name, "-")
	if len(parts) < 2 || !slices.Contains(workspaceAdjectives, parts[0]) || !slices.Contains(workspaceAnimals, parts[1]) {
		return false
	}
	switch len(parts) {
	case 2:
		return true
	case 3:
		_, err := strconv.ParseUint(parts[2], 10, 32)
		return err == nil
	}
	return false
}

// GenerateWorkspaceName returns a random "adjective-animal" name.
func GenerateWorkspaceName() string {
	adjective := workspaceAdjectives[rand.IntN(len(workspaceAdjectives))]
	animal := workspaceAnimals[rand.IntN(len(workspaceAnimals))]
	return adjective + "-" + animal
}

// GenerateUniqueWorkspaceName returns a name for which exists is false. After
// 100 taken names it appends a random number below 1000 instead.
func GenerateUniqueWorkspaceName(exists func(string) bool) string {
	const maxAttempts = 100
	for attempts := 1; ; attempts++ {
		name := GenerateWorkspaceName()
		if !exists(name) {
			return name
		}
		if attempts >= maxAttempts {
			return fmt.Sprintf("%s-%d", name, rand.Uint32()%1000)
		}
	}
}

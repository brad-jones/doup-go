package src

import (
	"reflect"
	"strings"

	"go.yaml.in/yaml/v4"
)

// YAML is written with 2 space indents, sequences indented under their key & no line wrapping.
var yamlDumpOptions = []yaml.Option{
	yaml.WithV4Defaults(),
	yaml.WithIndent(2),
	yaml.WithCompactSeqIndent(false),
	yaml.WithLineWidth(-1),
}

func decodeYAML(data []byte) (any, error) {
	var value any
	if err := yaml.Load(data, &value); err != nil {
		return nil, err
	}
	return normalizeYAML(value), nil
}

// jsonToYAML converts JSON to block style YAML, keeping the order of object members.
func jsonToYAML(data []byte) ([]byte, error) {
	var node yaml.Node
	if err := yaml.Load(data, &node); err != nil {
		return nil, err
	}
	clearStyles(&node)
	return yaml.Dump(&node, yamlDumpOptions...)
}

// clearStyles drops the flow & quoting styles JSON brings, so the YAML encoder picks the plainest style that still
// reads back the same, eg: a block literal for a multi-line string.
func clearStyles(node *yaml.Node) {
	node.Style = 0
	for _, child := range node.Content {
		clearStyles(child)
	}
}

// patchYAML edits the original YAML so it reads the same as updated (YAML too), touching only the values that
// differ, so comments, quoting, flow style & key order are kept as written. Values that are new or replaced are
// copied from updated, so they're formatted the way updated has them. As the document is re-encoded, blank lines &
// indentation are normalised.
//
// False when that isn't possible, eg: either doesn't parse or isn't a mapping, or the edited YAML doesn't read back
// the same as updated. The caller should then use updated as is.
func patchYAML(original, updated []byte) ([]byte, bool) {
	oldValue, err := decodeYAML(original)
	if err != nil {
		return nil, false
	}
	newValue, err := decodeYAML(updated)
	if err != nil {
		return nil, false
	}
	oldMap, ok1 := oldValue.(map[string]any)
	newMap, ok2 := newValue.(map[string]any)
	if !ok1 || !ok2 {
		return nil, false
	}

	var doc, newDoc yaml.Node
	if yaml.Load(original, &doc) != nil || yaml.Load(updated, &newDoc) != nil {
		return nil, false
	}
	root, newRoot := documentRoot(&doc), documentRoot(&newDoc)
	if root == nil || newRoot == nil || !patchMapping(root, newRoot, oldMap, newMap) {
		return nil, false
	}

	patched, err := yaml.Dump(&doc, yamlDumpOptions...)
	if err != nil {
		return nil, false
	}
	readBack, err := decodeYAML(patched)
	if err != nil || !reflect.DeepEqual(readBack, newValue) {
		return nil, false
	}
	return patched, true
}

func documentRoot(doc *yaml.Node) *yaml.Node {
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 && doc.Content[0].Kind == yaml.MappingNode {
		return doc.Content[0]
	}
	return nil
}

// patchMapping edits mapping from old into updated, the values of newMapping.
func patchMapping(mapping, newMapping *yaml.Node, old, updated map[string]any) bool {
	content := mapping.Content[:0:0]
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if _, keep := updated[mapping.Content[i].Value]; keep {
			content = append(content, mapping.Content[i], mapping.Content[i+1])
		}
	}
	mapping.Content = content

	// Walks newMapping rather than updated for its key order.
	for i := 0; i+1 < len(newMapping.Content); i += 2 {
		key, newNode := newMapping.Content[i].Value, newMapping.Content[i+1]
		newItem, ok := updated[key]
		if !ok {
			return false
		}
		oldItem, existed := old[key]
		switch {
		case !existed:
			mapping.Content = append(mapping.Content, newMapping.Content[i], newNode)
		case reflect.DeepEqual(oldItem, newItem):
		default:
			index := valueIndex(mapping, key)
			if index < 0 {
				return false
			}
			if !patchInPlace(mapping.Content[index], newNode, oldItem, newItem) {
				mapping.Content[index] = newNode
			}
		}
	}
	return true
}

func valueIndex(mapping *yaml.Node, key string) int {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return i + 1
		}
	}
	return -1
}

// patchSequence edits sequence from old into updated, the values of newSequence.
func patchSequence(sequence, newSequence *yaml.Node, old, updated []any) bool {
	if len(sequence.Content) != len(old) || len(newSequence.Content) != len(updated) {
		return false
	}
	for i := range min(len(old), len(updated)) {
		if reflect.DeepEqual(old[i], updated[i]) {
			continue
		}
		if !patchInPlace(sequence.Content[i], newSequence.Content[i], old[i], updated[i]) {
			sequence.Content[i] = newSequence.Content[i]
		}
	}
	if len(updated) > len(old) {
		sequence.Content = append(sequence.Content, newSequence.Content[len(old):]...)
	} else {
		sequence.Content = sequence.Content[:len(updated)]
	}
	return true
}

// patchInPlace edits node from old into updated, the value of newNode, keeping node's comments. False if they aren't
// the same kind of node.
func patchInPlace(node, newNode *yaml.Node, old, updated any) bool {
	if node.Kind != newNode.Kind {
		return false
	}
	switch node.Kind {
	case yaml.MappingNode:
		oldMap, ok1 := old.(map[string]any)
		newMap, ok2 := updated.(map[string]any)
		return ok1 && ok2 && patchMapping(node, newNode, oldMap, newMap)
	case yaml.SequenceNode:
		oldSeq, ok1 := old.([]any)
		newSeq, ok2 := updated.([]any)
		return ok1 && ok2 && patchSequence(node, newNode, oldSeq, newSeq)
	case yaml.ScalarNode:
		// A block scalar can't hold a single line value, otherwise the original quoting is kept.
		if node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 && !strings.Contains(newNode.Value, "\n") {
			node.Style = newNode.Style
		}
		node.Value, node.Tag = newNode.Value, newNode.Tag
		return true
	}
	return false
}

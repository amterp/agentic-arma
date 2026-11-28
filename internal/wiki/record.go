package wiki

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Record struct {
	Kind             string      `json:"kind"`
	Name             string      `json:"name"`
	Namespace        string      `json:"namespace,omitempty"`
	Aliases          []string    `json:"aliases,omitempty"`
	Description      string      `json:"description,omitempty"`
	ArgumentLocality string      `json:"argument_locality"`
	EffectLocality   string      `json:"effect_locality"`
	Syntax           []Syntax    `json:"syntax,omitempty"`
	Parameters       []Parameter `json:"parameters,omitempty"`
}

type Syntax struct {
	Call              string      `json:"call"`
	Parameters        []Parameter `json:"parameters,omitempty"`
	ReturnType        any         `json:"return_type"`
	ReturnDescription string      `json:"return_description,omitempty"`
	EffectLocality    string      `json:"effect_locality,omitempty"`
}

type Parameter struct {
	Name        string `json:"name"`
	Type        any    `json:"type"`
	Description string `json:"description,omitempty"`
	Optional    bool   `json:"optional,omitempty"`
	Default     string `json:"default,omitempty"`
}

type sourceParameter struct {
	Name        string
	Type        yaml.Node
	Description string
	Optional    bool
	Default     string
}

type sourceSyntax struct {
	Call   yaml.Node
	Params []sourceParameter
	Return []yaml.Node `yaml:"ret"`
	Effect string
}

type sourceRecord struct {
	Name        string
	ID          string
	Description string
	Alias       []string
	Syntax      []sourceSyntax
	Params      []sourceParameter
	ArgumentLoc string `yaml:"argument_loc"`
	EffectLoc   string `yaml:"effect_loc"`
}

func parseRecord(data []byte, namespace string) (Record, error) {
	var source sourceRecord
	if err := yaml.Unmarshal(data, &source); err != nil {
		return Record{}, err
	}
	record := Record{
		Kind: "command", Name: source.Name, Aliases: source.Alias, Description: source.Description,
		ArgumentLocality: locality(source.ArgumentLoc), EffectLocality: locality(source.EffectLoc),
	}
	if namespace != "" {
		record.Kind, record.Name, record.Namespace = "event", source.ID, namespace
	}
	if strings.TrimSpace(record.Name) == "" {
		return Record{}, fmt.Errorf("missing %s name", record.Kind)
	}
	var err error
	record.Parameters, err = parseParameters(source.Params)
	if err != nil {
		return Record{}, err
	}
	for _, variant := range source.Syntax {
		syntax, err := parseSyntax(record.Name, variant)
		if err != nil {
			return Record{}, err
		}
		record.Syntax = append(record.Syntax, syntax)
	}
	return record, nil
}

func locality(value string) string {
	if value == "" {
		return "Unspecified"
	}
	return value
}

func parseSyntax(name string, variant sourceSyntax) (Syntax, error) {
	call, err := formatCall(name, &variant.Call)
	if err != nil {
		return Syntax{}, err
	}
	params, err := parseParameters(variant.Params)
	if err != nil {
		return Syntax{}, err
	}
	syntax := Syntax{Call: call, Parameters: params, ReturnType: "Unknown", EffectLocality: variant.Effect}
	if len(variant.Return) > 0 {
		syntax.ReturnType, err = parseType(&variant.Return[0])
		if err != nil {
			return Syntax{}, err
		}
	}
	if len(variant.Return) > 1 && variant.Return[1].Tag != "!!null" {
		syntax.ReturnDescription = variant.Return[1].Value
	}
	return syntax, nil
}

func parseParameters(source []sourceParameter) ([]Parameter, error) {
	var params []Parameter
	for _, p := range source {
		typ, err := parseType(&p.Type)
		if err != nil {
			return nil, fmt.Errorf("parameter %q: %w", p.Name, err)
		}
		params = append(params, Parameter{
			Name: p.Name, Type: typ, Description: p.Description, Optional: p.Optional, Default: p.Default,
		})
	}
	return params, nil
}

func formatCall(name string, n *yaml.Node) (string, error) {
	switch n.Tag {
	case "!Unary":
		arg, err := formatArgument(n, 0)
		return name + " " + arg, err
	case "!Binary":
		if n.Kind == yaml.SequenceNode && len(n.Content) == 2 {
			left, err := formatArgument(n.Content[0], 0)
			if err != nil {
				return "", err
			}
			right, err := formatArgument(n.Content[1], 0)
			return left + " " + name + " " + right, err
		}
	case "!!str":
		if n.Value == "Nular" {
			return name, nil
		}
	}
	return "", fmt.Errorf("unrecognized call form %q", n.Tag)
}

func formatArgument(n *yaml.Node, depth int) (string, error) {
	if depth < 32 {
		switch n.Kind {
		case yaml.ScalarNode:
			return n.Value, nil
		case yaml.SequenceNode:
			parts := make([]string, 0, len(n.Content))
			for _, child := range n.Content {
				arg, err := formatArgument(child, depth+1)
				if err != nil {
					return "", err
				}
				parts = append(parts, arg)
			}
			return "[" + strings.Join(parts, ", ") + "]", nil
		}
	}
	return "", fmt.Errorf("unsupported call argument")
}

func parseType(n *yaml.Node) (any, error) {
	if n.Kind == 0 || n.Tag == "!!null" {
		return "Unknown", nil
	}
	return yamlValue(n, 0)
}

func yamlValue(n *yaml.Node, depth int) (any, error) {
	if depth >= 32 {
		return nil, fmt.Errorf("type nesting exceeds 32 levels")
	}
	var value any
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Tag != "!!null" {
			value = n.Value
		}
	case yaml.SequenceNode:
		items := make([]any, 0, len(n.Content))
		for _, child := range n.Content {
			item, err := yamlValue(child, depth+1)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		value = items
	case yaml.MappingNode:
		fields := make(map[string]any, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("non-scalar type key")
			}
			field, err := yamlValue(n.Content[i+1], depth+1)
			if err != nil {
				return nil, err
			}
			fields[key.Value] = field
		}
		value = fields
	default:
		return nil, fmt.Errorf("unsupported type value")
	}
	if strings.HasPrefix(n.Tag, "!") && !strings.HasPrefix(n.Tag, "!!") {
		return map[string]any{strings.TrimPrefix(n.Tag, "!"): value}, nil
	}
	return value, nil
}

package devtool

import (
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	json "hitkeep/jsonapi"
)

//go:embed catalog.json
var embeddedCatalogJSON []byte

type catalogSpec struct {
	SchemaVersion string            `json:"schema_version"`
	Tools         map[string]string `json:"tools"`
	Variants      []Variant         `json:"variants"`
	RaceShards    struct {
		Order    []string            `json:"order"`
		Prefixes map[string][]string `json:"prefixes"`
	} `json:"race_shards"`
	Gates []Gate `json:"gates"`
}

var (
	catalogTools      map[string]string
	variants          []Variant
	gates             []Gate
	raceShardNames    []string
	raceShardPrefixes map[string][]string
)

func init() {
	var spec catalogSpec
	if err := json.Unmarshal(embeddedCatalogJSON, &spec); err != nil {
		panic(fmt.Sprintf("devtool: decode embedded catalog.json: %v", err))
	}
	if spec.SchemaVersion != SchemaVersion {
		panic(fmt.Sprintf("devtool: catalog.json schema_version = %q, want %q", spec.SchemaVersion, SchemaVersion))
	}
	catalogTools = spec.Tools
	variants = spec.Variants
	raceShardNames = spec.RaceShards.Order
	raceShardPrefixes = spec.RaceShards.Prefixes
	gates = make([]Gate, len(spec.Gates))
	for i, gate := range spec.Gates {
		gate.Command = expandToolPlaceholders(gate.Command, catalogTools)
		gates[i] = gate
	}
}

func expandToolPlaceholders(args []string, tools map[string]string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		expanded := arg
		for key, version := range tools {
			expanded = strings.ReplaceAll(expanded, "{{tool:"+key+"}}", version)
		}
		if strings.Contains(expanded, "{{tool:") {
			panic(fmt.Sprintf("devtool: unresolved tool placeholder in %q", expanded))
		}
		out[i] = expanded
	}
	return out
}

func ToolVersion(name string) string {
	return catalogTools[name]
}

func CatalogSnapshot() Catalog {
	catalog := Catalog{
		SchemaVersion: SchemaVersion,
		Tools:         cloneMap(catalogTools),
		Variants:      cloneVariants(),
		Gates:         cloneGates(),
		Profiles:      []string{"changed", "complete", "pr", "full"},
	}
	for index := range catalog.Gates {
		agentCommand := agentOptimizedCommand(catalog.Gates[index].Command)
		if !slices.Equal(agentCommand, catalog.Gates[index].Command) {
			catalog.Gates[index].AgentCommand = agentCommand
		}
	}
	return catalog
}

func VariantByID(id string) (Variant, error) {
	for _, variant := range variants {
		if variant.ID == id {
			return cloneVariant(variant), nil
		}
	}
	return Variant{}, fmt.Errorf("unknown variant %q", id)
}

func GateByID(id string) (Gate, error) {
	for _, gate := range gates {
		if gate.ID == id {
			return cloneGate(gate), nil
		}
	}
	return Gate{}, fmt.Errorf("unknown gate %q", id)
}

func ValidateRunRequest(request RunRequest) error {
	switch request.Kind {
	case "setup":
		return nil
	case "build", "smoke":
		if request.Variant == "" {
			request.Variant = "self-hosted"
		}
		if _, err := VariantByID(request.Variant); err != nil {
			return err
		}
		if request.Kind == "build" && request.Target != "binary" && request.Target != "image" {
			return errors.New("build target must be binary or image")
		}
		return nil
	case "qa":
		if !slices.Contains([]string{"changed", "complete", "pr", "full"}, request.Profile) {
			return errors.New("qa profile must be changed, complete, pr, or full")
		}
		// Plan IDs name a file under the state directory, so only accept what qaPlanID produces.
		if request.PlanID != "" {
			if _, err := hex.DecodeString(request.PlanID); err != nil || len(request.PlanID) != 24 || strings.ToLower(request.PlanID) != request.PlanID {
				return errors.New("qa plan_id must be 24 lowercase hex characters")
			}
		}
		for _, id := range request.GateIDs {
			if _, err := GateByID(id); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported run kind %q", request.Kind)
	}
}

func finiteRunKind(kind string) bool {
	switch kind {
	case "setup", "qa", "build", "smoke":
		return true
	default:
		return false
	}
}

func profileGateIDs(profile string) []string {
	var ids []string
	for _, gate := range gates {
		if slices.Contains(gate.Profiles, profile) {
			ids = append(ids, gate.ID)
		}
	}
	return ids
}

func cloneVariants() []Variant {
	out := make([]Variant, 0, len(variants))
	for _, variant := range variants {
		out = append(out, cloneVariant(variant))
	}
	return out
}

func cloneVariant(variant Variant) Variant {
	variant.BuildTags = slices.Clone(variant.BuildTags)
	variant.Environment = cloneMap(variant.Environment)
	return variant
}

func cloneGates() []Gate {
	out := make([]Gate, 0, len(gates))
	for _, gate := range gates {
		out = append(out, cloneGate(gate))
	}
	return out
}

func cloneGate(gate Gate) Gate {
	gate.Command = slices.Clone(gate.Command)
	gate.AgentCommand = slices.Clone(gate.AgentCommand)
	gate.Profiles = slices.Clone(gate.Profiles)
	gate.Paths = slices.Clone(gate.Paths)
	gate.ChangeAreas = slices.Clone(gate.ChangeAreas)
	gate.Dependencies = slices.Clone(gate.Dependencies)
	return gate
}

func cloneMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	maps.Copy(out, in)
	return out
}

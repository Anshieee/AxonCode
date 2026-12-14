package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"axoncode/agent"
	"axoncode/mcp"
	"axoncode/tools"
)

func PrefixSignature(workspace, catalog string) string {
	core := agent.BuildSystemPrompt(workspace, catalog, "")

	specs := make([]tools.OpenAIToolSpec, 0, len(tools.Tools))
	for _, t := range tools.Tools {
		specs = append(specs, t.ToOpenAISpec())
	}
	toolsJSON := agent.MarshalToolSpecs(specs)

	servers, _ := mcp.LoadConfig()
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })
	mcpJSON, _ := json.Marshal(servers)

	h := sha256.New()
	h.Write([]byte(core))
	h.Write([]byte{0})
	h.Write([]byte(toolsJSON))
	h.Write([]byte{0})
	h.Write(mcpJSON)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

package mcp_test

import (
	"encoding/json"
	"strings"
	"testing"

	tracemcp "github.com/mrchatam/Trace/internal/mcp"
)

// #139/#140 MCP: trace_decide claim/actors/claims/claim_release.
func TestMCPActorClaims(t *testing.T) {
	dir, ctx := writeFixture(t)
	srv := addServer(t, dir)

	res, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "claim", SessionID: "sess-a", Actor: "agent:a",
		Path: "internal/gate/**", Note: "rewiring",
	})
	if err != nil {
		t.Fatal(err)
	}
	text := tracemcp.ResultText(t, res)
	var claimRes struct {
		Result struct {
			Claim struct {
				ID string `json:"id"`
			} `json:"claim"`
		} `json:"claim_result"`
	}
	if err := json.Unmarshal([]byte(text), &claimRes); err != nil || claimRes.Result.Claim.ID == "" {
		t.Fatalf("claim text=%s err=%v", text, err)
	}

	res, _, err = tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "actors", SessionID: "sess-b", Actor: "agent:b",
		Path: "internal/gate/gate.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	if text = tracemcp.ResultText(t, res); !strings.Contains(text, "sess-a") {
		t.Fatalf("actors text=%s", text)
	}

	res, _, err = tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{Action: "claims"})
	if err != nil {
		t.Fatal(err)
	}
	if text = tracemcp.ResultText(t, res); !strings.Contains(text, `"count":1`) {
		t.Fatalf("claims text=%s", text)
	}

	res, _, err = tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "claim_release", SessionID: "sess-a", ClaimID: claimRes.Result.Claim.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, _, err = tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{Action: "claims"})
	if err != nil {
		t.Fatal(err)
	}
	if text = tracemcp.ResultText(t, res); !strings.Contains(text, `"count":0`) {
		t.Fatalf("claims after release=%s", text)
	}
}

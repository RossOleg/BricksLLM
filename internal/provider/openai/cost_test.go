package openai

import (
	"math"
	"testing"
)

// Every model sold on the pricing page has to be priced, or its requests are
// recorded as free.
func TestCurrentModelsArePriced(t *testing.T) {
	ce := NewCostEstimator(OpenAiPerThousandTokenCost, nil)

	for _, model := range []string{
		"gpt-6.2-astra", "gpt-6.2-sol", "gpt-6.1-sol", "gpt-6.1-terra",
		"gpt-6-astra", "gpt-6-sol", "gpt-6-luna",
		"gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna",
	} {
		cost, err := ce.EstimateTotalCost(model, 1000, 1000)
		if err != nil || cost <= 0 {
			t.Errorf("%s: cost %v, err %v", model, cost, err)
		}
	}
}

// The numbers come from a real gpt-6-luna chat completion: $0.10 per million
// prompt tokens and $0.50 per million completion tokens.
func TestGpt6LunaCost(t *testing.T) {
	ce := NewCostEstimator(OpenAiPerThousandTokenCost, nil)

	cost, err := ce.EstimateTotalCost("gpt-6-luna", 866, 1097)
	if err != nil {
		t.Fatal(err)
	}

	want := 866*0.10/1e6 + 1097*0.50/1e6
	if math.Abs(cost-want) > 1e-12 {
		t.Fatalf("cost %v, want %v", cost, want)
	}
}

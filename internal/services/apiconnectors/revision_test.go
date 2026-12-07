package apiconnectors

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSecretChangedOutOfBand(t *testing.T) {
	s := func(v string) *string { return &v }
	cases := []struct {
		name    string
		known   types.String
		current *string
		want    bool
	}{
		{"same revision", types.StringValue("r1"), s("r1"), false},
		{"rotated elsewhere", types.StringValue("r1"), s("r2"), true},
		{"no prior revision (upgrade)", types.StringNull(), s("r2"), false},
		{"server reports none", types.StringValue("r1"), nil, false},
		{"unknown during apply", types.StringUnknown(), s("r2"), false},
	}
	for _, tc := range cases {
		if got := secretChangedOutOfBand(tc.known, tc.current); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

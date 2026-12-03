package eino

import "testing"

func TestExtractJSONContent(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "raw",
			in:   `{"title":"t"}`,
			want: `{"title":"t"}`,
		},
		{
			name: "fenced",
			in:   "```json\n{\"title\":\"t\"}\n```",
			want: `{"title":"t"}`,
		},
		{
			name: "surrounding text",
			in:   "Here is the plan:\n{\"title\":\"t\",\"steps\":[]}\nThanks",
			want: `{"title":"t","steps":[]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractJSONContent(tc.in)
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

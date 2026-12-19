package api

import (
	"reflect"
	"testing"
)

func TestRestartArgsPreservesPortAndDropsBindHost(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "addr host and port",
			in:   []string{"-addr", "127.0.0.1:18095", "-dir", "C:\\data", "-open-browser=false"},
			want: []string{"-dir", "C:\\data", "-open-browser=false", "-port", "18095"},
		},
		{
			name: "addr equals form",
			in:   []string{"--addr=0.0.0.0:8091", "-auth", "u:p"},
			want: []string{"-auth", "u:p", "-port", "8091"},
		},
		{
			name: "addr port only",
			in:   []string{"-addr", "18096", "-dir", "d"},
			want: []string{"-dir", "d", "-port", "18096"},
		},
		{
			name: "host and port flags",
			in:   []string{"-host", "0.0.0.0", "-port", "18097", "-dir", "d"},
			want: []string{"-dir", "d", "-port", "18097"},
		},
		{
			name: "addr overrides port",
			in:   []string{"-port", "8090", "-addr", "127.0.0.1:18095"},
			want: []string{"-port", "18095"},
		},
		{
			name: "no bind flags",
			in:   []string{"-port=8090", "-dir", "d"},
			want: []string{"-dir", "d", "-port", "8090"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := restartArgs(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("restartArgs(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

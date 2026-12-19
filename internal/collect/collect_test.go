package collect

import "testing"

func TestAdaptersRegistered(t *testing.T) {
	for _, kind := range []string{"gmail", "mail", "vkworkspace"} {
		a, ok := Get(kind)
		if !ok || a.Kind() != kind || len(a.ReadTools()) == 0 || len(a.Sources()) == 0 {
			t.Fatalf("adapter %s is not registered: %v", kind, a)
		}
	}
}

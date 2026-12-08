package java

import "testing"

func TestGameJavaMajor(t *testing.T) {
	neo := Runtime{ExactMajor: true}
	current := `openjdk version "25.0.1" 2025-10-21`
	legacy := `openjdk version "17.0.17" 2025-10-21`
	if neo.accepts(current, 17) || !neo.accepts(legacy, 17) || neo.accepts(legacy, 25) {
		t.Fatal("a version-locked game needs its declared Java major")
	}
	if !(Runtime{}).accepts(current, 17) || (Runtime{}).accepts(legacy, 25) {
		t.Fatal("the existing minimum-major policy must still accept newer Java")
	}
}

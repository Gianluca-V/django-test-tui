package engine

import "testing"

// TestPytest_SatisfiesEngineInterface is a compile-time-shaped assertion
// that Pytest implements the Engine interface, so it can be selected the
// same way Django{} is (see engine.go's Engine interface).
func TestPytest_SatisfiesEngineInterface(t *testing.T) {
	var _ Engine = Pytest{}
}

func TestPytest_Name(t *testing.T) {
	if got := (Pytest{}).Name(); got != "pytest" {
		t.Fatalf("Name() = %q, want %q", got, "pytest")
	}
}

func TestPytest_FindRoot_DelegatesToFindPytestRoot(t *testing.T) {
	dir := t.TempDir()
	writeMarker(t, dir, "pytest.ini", "[pytest]\n")

	got, err := (Pytest{}).FindRoot(dir)
	if err != nil {
		t.Fatalf("FindRoot() error = %v, want nil", err)
	}
	want, wantErr := FindPytestRoot(dir)
	if wantErr != nil {
		t.Fatalf("FindPytestRoot() error = %v, want nil", wantErr)
	}
	if got != want {
		t.Fatalf("FindRoot() = %q, want %q (must delegate to FindPytestRoot)", got, want)
	}
}

func TestPytest_FindRoot_NoMarkers_ReturnsError(t *testing.T) {
	dir := t.TempDir()

	if _, err := (Pytest{}).FindRoot(dir); err == nil {
		t.Fatal("FindRoot() error = nil, want error for a directory with no pytest markers")
	}
}

func TestPytest_Invocation_IsRunPassNotCollectOnly(t *testing.T) {
	inv, ok := (Pytest{}).Invocation().(PytestInvocation)
	if !ok {
		t.Fatalf("Invocation() = %T, want PytestInvocation", (Pytest{}).Invocation())
	}
	if inv.CollectOnly {
		t.Fatal("Invocation().CollectOnly = true, want false (a normal run invocation, not collect-only)")
	}
}

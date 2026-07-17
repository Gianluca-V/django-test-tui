package pyshim

import "os"

// BuildPYTHONPATH prepends dir (the extracted shim's temp directory,
// containing the randomized package) to the existing PYTHONPATH value,
// using the OS-appropriate list separator (os.PathListSeparator: ";" on
// Windows, ":" elsewhere -- never hardcoded), preserving every existing
// entry.
func BuildPYTHONPATH(existing, dir string) string {
	if existing == "" {
		return dir
	}
	return dir + string(os.PathListSeparator) + existing
}

// TestRunnerArg builds the --testrunner=<pkg>.runner.NDJSONRunner value
// for the given extracted shim package name. NDJSONRunner lives in the
// "runner" submodule specifically (not re-exported by the package's
// __init__.py, which deliberately imports nothing eagerly so every other
// submodule stays importable without Django installed) -- Django's
// get_runner() imports everything but the last dotted segment as a module
// and getattrs the last segment, so the ".runner" segment must be present
// explicitly.
func TestRunnerArg(packageName string) string {
	return packageName + ".runner.NDJSONRunner"
}

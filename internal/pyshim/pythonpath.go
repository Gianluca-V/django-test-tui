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

// TestRunnerArg builds the --testrunner=<pkg>.NDJSONRunner value for the
// given extracted shim package name.
func TestRunnerArg(packageName string) string {
	return packageName + ".NDJSONRunner"
}

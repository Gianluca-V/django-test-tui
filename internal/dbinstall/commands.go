// Package dbinstall implements the "guided local-DB-install" pre-flight
// (spec: guided-db-install; design: "guided-db-install -- pre-flight, not
// a provider"). It has exactly two responsibilities: (1) detect whether a
// profile's declared DB is already reachable (Detect), and (2) build the
// EXACT per-OS privileged command string a user would need to run to
// install it (Command).
//
// SECURITY INVARIANT: this package MUST NEVER execute a privileged
// install command itself -- no os/exec, no sudo, no UAC elevation, under
// any configuration (spec: guided-db-install/No Self-Escalation). Every
// function here is a pure string builder or a plain TCP dial check;
// callers (internal/ui/installconfirm, cmd/runner) are responsible for
// PRINTING Command's output for the user to run with their own
// privileges -- never for running it. TestPackage_NeverImportsOSExec
// (see security_test.go) structurally enforces the "no os/exec import"
// half of this invariant; there is deliberately no "install" function
// anywhere in this package for the other half to guard.
package dbinstall

// Engine identifies the DB engine a guided-install command targets.
type Engine string

const (
	// EnginePostgres selects the PostgreSQL server package.
	EnginePostgres Engine = "postgres"
	// EngineMySQL selects the MySQL server package.
	EngineMySQL Engine = "mysql"
)

// commandTable is the per-GOOS, per-Engine EXACT privileged command
// string table (design: "per-OS command TABLE keyed by GOOS+engine
// returning the EXACT string"). Only "linux" (Debian/apt-based) and
// "windows" are supported -- macOS is explicitly out of scope (spec:
// "Out of Scope -- macOS support"). These strings are NEVER executed by
// this package or any of its callers; they are only ever displayed for
// the user to run themselves with their own sudo/UAC privileges.
var commandTable = map[string]map[Engine]string{
	"linux": {
		EnginePostgres: "sudo apt-get install -y postgresql",
		EngineMySQL:    "sudo apt-get install -y mysql-server",
	},
	"windows": {
		EnginePostgres: "choco install postgresql -y",
		EngineMySQL:    "choco install mysql -y",
	},
}

// Command returns the exact privileged install command string for engine
// on goos (typically runtime.GOOS), and ok=true when that (goos, engine)
// pair has a known recipe. ok=false (with an empty string) covers every
// unsupported combination -- an unknown GOOS (e.g. "darwin"), an unknown
// Engine, or either left blank -- rather than guessing or synthesizing a
// command. Command performs no I/O and has no side effects: it is a pure
// lookup, never an execution (security: see the package doc comment).
func Command(goos string, engine Engine) (string, bool) {
	byEngine, ok := commandTable[goos]
	if !ok {
		return "", false
	}
	cmd, ok := byEngine[engine]
	if !ok {
		return "", false
	}
	return cmd, true
}

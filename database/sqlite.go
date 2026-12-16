package database

// The SQLite driver is pure Go and registers itself under the name "sqlite3",
// so every sql.Open("sqlite3", ...) in this package reaches it without a build
// tag and without CGO. Keeping exactly one driver is what lets the binary be
// built with CGO_ENABLED=0 and run on an image with no libc.
//
// There is deliberately no second driver behind a build tag. The pair this
// replaced registered a CGO-based driver for "cgo" builds and a different
// pure-Go one for "!cgo" builds, which meant the connection settings in the
// DSN were honoured in one build and silently ignored in the other: a build
// without CGO ran with no WAL and no busy timeout while the DSN still said
// otherwise.
//
// The driver supplies its own SQLite build through go-sqlite3-wasm, so the
// go-sqlite3/embed package must not be imported as well; doing so pulls in a
// second copy and the driver logs a warning saying as much.
import _ "github.com/ncruces/go-sqlite3/driver" // registers the "sqlite3" driver

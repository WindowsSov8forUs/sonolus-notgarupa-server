// Command launcher runs devserver in the container and keeps it up to date.
//
// It owns the listening socket and passes it to a devserver child process
// (-listen-fd), so a new server binary takes over without a gap: the new child
// starts on the same socket, and only once it reports ready (-ready-fd) is the
// old one stopped, finishing its requests. A child that fails to become ready
// is stopped and its version is not tried again automatically; a child that
// crashes is restarted, and a new version that keeps crashing right after the
// switch is rolled back.
//
// The updater (update.go) checks the GitHub Releases every
// NOTGARUPA_UPDATE_INTERVAL: the engine and the four generators (public,
// installed with seed.sh; the server reloads them from the active file) and,
// with NOTGARUPA_GITHUB_TOKEN, the server itself (a private repository).
// Content that the server refuses to load is rolled back the same way. What
// it does is recorded (events.go): the latest in memory, all of it in the
// PostgreSQL database when one is configured (NOTGARUPA_DATABASE_URL or PG*).
//
//	launcher [devserver flags]           run (the container's entrypoint does this)
//	launcher status                      versions, available updates, last errors and events
//	launcher history [count]             the latest update events
//	launcher check                       check now; apply what the policies allow
//	launcher apply content|server        apply the available update regardless of the policy
//	launcher rollback                    switch the server back to its previous version
//
// The commands talk to the running launcher over a unix socket
// (NOTGARUPA_LAUNCHER_SOCKET), e.g. `docker compose exec server /app/launcher status`.
package main

import (
	"fmt"
	"os"
)

func main() {
	cfg := loadConfig()
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "status", "history", "check", "apply", "rollback":
			os.Exit(command(cfg, os.Args[1:]))
		}
	}
	if err := run(cfg, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "launcher:", err)
		os.Exit(1)
	}
}

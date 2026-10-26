package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
)

// envPrefix prefixes the environment variable of each flag: -official-cache
// is NOTGARUPA_OFFICIAL_CACHE.
const envPrefix = "NOTGARUPA_"

// envName is the environment variable of a flag.
func envName(flagName string) string {
	return envPrefix + strings.ToUpper(strings.ReplaceAll(flagName, "-", "_"))
}

// applyEnv sets every flag that the command line leaves out from its
// environment variable, so a container is configured with environment
// variables only. The command line wins over the environment. A repeatable
// flag (-pack) takes a comma-separated list. -version has no variable.
func applyEnv(fs *flag.FlagSet) error {
	given := map[string]bool{"version": true}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	var err error
	fs.VisitAll(func(f *flag.Flag) {
		value, ok := os.LookupEnv(envName(f.Name))
		if !ok || given[f.Name] || err != nil {
			return
		}
		values := []string{value}
		if _, list := f.Value.(*packList); list {
			values = nil
			for _, v := range strings.Split(value, ",") {
				if v = strings.TrimSpace(v); v != "" {
					values = append(values, v)
				}
			}
		}
		for _, v := range values {
			if e := f.Value.Set(v); e != nil {
				err = fmt.Errorf("%s: %w", envName(f.Name), e)
				return
			}
		}
	})
	return err
}

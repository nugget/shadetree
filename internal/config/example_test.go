package config_test

import (
	"fmt"

	"github.com/nugget/shadetree/internal/config"
)

// A command passes os.Getenv; this example supplies a synthetic environment.
func ExampleLoad() {
	env := map[string]string{
		config.DatabaseURLEnv: "postgres://shadetree@127.0.0.1/shadetree",
		config.TimezoneEnv:    "America/Chicago",
	}
	cfg, err := config.Load(func(key string) string { return env[key] })
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(cfg.Location)

	_, err = config.Load(func(string) string { return "" })
	fmt.Println(err)
	// Output:
	// America/Chicago
	// SHADETREE_DATABASE_URL is required
}

func ExampleLoadServe() {
	unset := func(string) string { return "" }
	serve, err := config.LoadServe(unset)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%s %q\n", serve.Listen, serve.GarageName)

	public := func(key string) string {
		if key == config.ListenEnv {
			return "0.0.0.0:8080"
		}
		return ""
	}
	_, err = config.LoadServe(public)
	fmt.Println(err)
	// Output:
	// 127.0.0.1:8080 "Shadetree"
	// SHADETREE_LISTEN must be a loopback IP address and port, such as 127.0.0.1:8080; the pages it serves have no sign-in
}

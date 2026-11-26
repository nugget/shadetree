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

	// Behind a tailnet-only reverse proxy, a public URL allows the address and
	// pins the pages to its host name.
	proxied := func(key string) string {
		switch key {
		case config.ListenEnv:
			return ":8080"
		case config.PublicURLEnv:
			return "https://shadetree.example.net"
		}
		return ""
	}
	serve, err = config.LoadServe(proxied)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%s %s\n", serve.Listen, serve.PublicHost)
	// Output:
	// 127.0.0.1:8080 "Shadetree"
	// SHADETREE_LISTEN must be a loopback IP address and port, such as 127.0.0.1:8080, unless SHADETREE_PUBLIC_URL is set; Shadetree has no sign-in yet
	// :8080 shadetree.example.net
}

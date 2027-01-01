// Command settings regenerates the settings reference from the config key table.
package main

import (
	"beamplay/internal/config"
	"beamplay/internal/config/settingsref"
	"flag"
	"log"
	"os"
)

func main() {
	output := flag.String("output", "", "settings Markdown destination")
	flag.Parse()
	if *output == "" {
		log.Fatal("-output is required")
	}
	if err := os.WriteFile(*output, []byte(settingsref.Markdown(config.Keys())), 0644); err != nil {
		log.Fatal(err)
	}
}

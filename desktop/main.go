package main

import (
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"nexus/desktop/internal/app"
	"nexus/desktop/internal/nexusapi"
)

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func main() {
	client := nexusapi.New(
		env("NEXUS_URL", "http://127.0.0.1:8080"),
		env("NEXUS_AUTH_USER", "nexus"),
		os.Getenv("NEXUS_AUTH_PASSWORD"),
	)
	a := app.New(client)

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:     "Nexus Desktop",
			Width:     1100,
			Height:    720,
			MinWidth:  900,
			MinHeight: 600,
			StateKey:  "main",
			Content:   ui.View(a.View),
		})
		a.Start()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// Command railpack-go is the Go fixture for the hardened-mode recipe test.
package main

import (
	"log"
	"net/http"
	"os"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("canette-hardened-go\n"))
	})
	log.Fatal(http.ListenAndServe(":"+port, nil))
}

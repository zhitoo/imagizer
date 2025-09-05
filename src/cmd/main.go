package main

import (
	"log"
	"net/http"

	"github.com/zhitoo/imagizer/src/api/handlers"
)

func main() {
	http.HandleFunc("/", handlers.ResizeHandler)
	addr := ":8080"
	log.Printf("listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, nil))
}

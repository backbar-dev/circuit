// A fixture app for circuit routes: it prints its route table with -routes.
package main

import (
	"flag"
	"fmt"
	"net/http"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/router"
)

func main() {
	routes := flag.Bool("routes", false, "print the routes and exit")
	flag.Parse()
	ok := func(http.ResponseWriter, *http.Request) {}
	rt := router.New(router.Options{PublicOrigin: "https://notices.example.org"})
	rt.HandleFunc("GET /{$}", access.Public("the landing page"), ok)
	rt.HandleFunc("GET /notices/", access.Role("user"), ok)
	rt.HandleFunc("POST /notices/{id}/approve", access.Role("editor"), ok)
	rt.HandleFunc("GET /board", access.UserOrNetwork(), ok)
	if *routes {
		fmt.Print(rt.Table())
	}
}

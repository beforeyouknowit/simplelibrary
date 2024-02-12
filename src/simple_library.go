package main

import (
	"fmt"

	_ "github.com/go-kivik/couchdb/v3" // Kivik's CoucbDB v3 driver
	kivik "github.com/go-kivik/kivik/v3"
)

func main() {
	fmt.Println("Welcome to Simple Library.")
	fmt.Println("Attempting to connect to CouchDB database...")

	client, _ := kivik.New("couch", "http://username:password@localhost:5984/")
	err := client.Authenticate(ctx, coucbdb.BasicAuth("simplelibrary", "simplelibrary"))
}

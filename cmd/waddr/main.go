// Command waddr prints the W... deposit address for a deposit contract and a user id.
//
//	go run ./cmd/waddr <C... contract id> <user id>
package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/Fury03/manivard/internal/address"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: waddr <C... contract id> <user id>")
		os.Exit(2)
	}
	id, err := strconv.ParseUint(os.Args[2], 10, 64)
	if err != nil {
		fmt.Fprintln(os.Stderr, "user id:", err)
		os.Exit(2)
	}
	w, err := address.Derive(os.Args[1], id)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(w)
}

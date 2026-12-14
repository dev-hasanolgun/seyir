// Bilgisayarda deneme: çekirdeği açar ve adresini yazar (iPad'e gerek kalmadan API ve akış denenir).
//   go run ./cmd/yerel [klasor]
package main

import (
	"fmt"
	"os"
	"os/signal"

	"github.com/dev-hasanolgun/seyir/cekirdek/sunucu"
)

func main() {
	dir := os.TempDir() + "/seyir-yerel"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	s, err := sunucu.Start(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(s.Base)
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	<-c
	s.Close()
}

// MyHongguo is a standalone 红果短剧 client: browse, play and download,
// with its own anonymous device identity, apart from MyDouyin.
package main

import (
	"log"

	"myhongguo/internal/app"
)

func main() {
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

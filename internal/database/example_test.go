package database_test

import (
	"context"
	"fmt"

	"github.com/nugget/shadetree/internal/database"
)

// ExampleOpen_unencodedPassword shows a URL refused before any connection is
// attempted: the raw "@" in the password would otherwise move "XsPzr8" into the
// host list. The error does not repeat the URL. Written as p%40XsPzr8, the same
// password passes this check, and Open goes on to connect.
func ExampleOpen_unencodedPassword() {
	_, err := database.Open(context.Background(), "postgres://fleet:p@XsPzr8@db.example.invalid/shadetree")
	fmt.Println(err)
	// Output:
	// parse database URL: invalid connection string: percent-encode /, ?, #, and @ in the user name and password, and write any other @ as %40
}

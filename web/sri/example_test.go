package sri_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/web/sri"
)

func Example() {
	body := []byte("alert('Hello, world.');")

	// Compute the integrity attribute for a file you publish.
	integrity := sri.Sum(sri.SHA384, body)
	fmt.Println(integrity)

	// Check a fetched body against it.
	fmt.Println(sri.Verify(body, integrity))
	fmt.Println(sri.Verify([]byte("tampered"), integrity))
	// Output:
	// sha384-H8BRh8j48O9oYatfu5AZzq6A9RINhZO5H16dQZngK7T62em8MUt1FLm52t+eX6xO
	// <nil>
	// sri: integrity mismatch
}

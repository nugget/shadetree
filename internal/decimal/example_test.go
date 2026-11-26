package decimal_test

import (
	"fmt"

	"github.com/nugget/shadetree/internal/decimal"
)

func ExampleParseScaled() {
	for _, text := range []string{"35.43", "35.4", "4.005", "1209.4999", "$35.43"} {
		cents, err := decimal.ParseScaled(text, 2)
		if err != nil {
			fmt.Println(err)
			continue
		}
		fmt.Println(text, "is", cents, "cents")
	}
	// Output:
	// 35.43 is 3543 cents
	// 35.4 is 3540 cents
	// 4.005 is 401 cents
	// 1209.4999 is 120950 cents
	// "$35.43" is not a non-negative decimal number
}

func ExampleFormatScaled() {
	fmt.Println(decimal.FormatScaled(3543, 2))
	fmt.Println(decimal.FormatScaled(5, 2))
	fmt.Println(decimal.FormatScaled(101250, 4))
	fmt.Println(decimal.FormatScaled(1210, 0))
	// Output:
	// 35.43
	// 0.05
	// 10.1250
	// 1210
}

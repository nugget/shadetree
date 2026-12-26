package api

import (
	"testing"

	"github.com/nugget/shadetree/internal/database/dbtest"
)

var apiTemplate dbtest.Template

func TestMain(m *testing.M) {
	m.Run()
	if err := apiTemplate.Close(); err != nil {
		panic(err)
	}
}

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBoardDiscussionRejectsOverflowingItemNumber(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/issues/items/9223372036854775808/activity", nil)
	request.SetPathValue("number", "9223372036854775808")
	if item := boardItemFrom(request); item.number != 0 {
		t.Fatalf("overflowing item was parsed as %d", item.number)
	}
}

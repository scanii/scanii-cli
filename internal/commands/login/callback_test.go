package login

import (
	"net/http"
	"testing"
	"time"
)

func TestCallbackTakesOneAnswer(t *testing.T) {
	c, err := listen("thestate")
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	c.page <- "done"
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i, want := range []int{http.StatusSeeOther, http.StatusNotFound} {
		resp, err := client.Get("http://127.0.0.1:" + c.port() + "/callback?state=thestate&code=thecode")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("request %d: got %d, want %d", i+1, resp.StatusCode, want)
		}
	}
	if got := <-c.answers; got.code != "thecode" {
		t.Errorf("got %+v", got)
	}
}

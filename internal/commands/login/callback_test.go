package login

import (
	"net/http"
	"testing"
	"time"
)

func TestCallbackTakesOneAnswer(t *testing.T) {
	linger := Linger
	Linger = 300 * time.Millisecond
	defer func() { Linger = linger }()
	c, err := listen("thestate")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(code string) (int, error) {
		resp, err := client.Get("http://127.0.0.1:" + c.port() + "/callback?state=thestate&code=" + code)
		if err != nil {
			return 0, err
		}
		_ = resp.Body.Close()
		return resp.StatusCode, nil
	}
	first := make(chan int, 1)
	go func() {
		status, _ := get("thecode")
		first <- status
	}()
	if got := <-c.answers; got.code != "thecode" {
		t.Errorf("got %+v", got)
	}
	c.finish("done")
	if status := <-first; status != http.StatusSeeOther {
		t.Errorf("the first: got %d", status)
	}
	for code, want := range map[string]int{"thecode": http.StatusSeeOther, "another": http.StatusNotFound} {
		if status, err := get(code); status != want {
			t.Errorf("%s after the answer: got %d %v, want %d", code, status, err, want)
		}
	}
	if len(c.answers) != 0 {
		t.Error("a repeat was taken as an answer")
	}
	c.close()
	if _, err := get("thecode"); err == nil {
		t.Error("still listening")
	}
}

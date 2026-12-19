package trade_test

import (
	"game/internal/trade"
	"math"
	"strings"
	"testing"
)

func TestMarketActionShapes(t *testing.T) {
	for kind, body := range map[string]string{
		"tradeCreate":   `{"target":"p","give":{"military":["1","18446744073709551615"],"resources":[1,2,3,4,5,6,7]},"want":{"count":2}}`,
		"tradeAccept":   `{"id":"t1","give":{"military":["2"]}}`,
		"tradeReject":   `{"id":"t1"}`,
		"tradeCancel":   `{"id":"t1"}`,
		"auctionCancel": `{"id":"t1"}`,
		"auctionCreate": `{"give":{"military":["1"]}}`,
		"systemSell":    `{"give":{"resources":[1,0,0,0,0,0,0]}}`,
		"auctionBid":    `{"id":"t1","price":9223372036854775807}`,
	} {
		a, err := trade.ParseAction(kind, []byte(body))
		if !trade.IsAction(kind) || err != nil {
			t.Fatal(kind, err)
		}
		if kind == "tradeCreate" && (a.Target != "p" || len(a.Give.Military) != 2 || a.Give.Resources[6] != 7 || a.Want.Count != 2) {
			t.Fatal(a)
		}
		if kind == "auctionBid" && (a.ID != "t1" || a.Price != math.MaxInt64) {
			t.Fatal(a)
		}
	}
	if _, err := trade.ParseAction("tradeAccept", []byte(`{"id":"t1"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := trade.ParseAction("tradeCreate", []byte(`{"target":"p","give":{"military":["1"]}}`)); err != nil {
		t.Fatal(err)
	}
}

func TestMarketActionStrictInput(t *testing.T) {
	reject := func(kind, body string) {
		t.Helper()
		if _, err := trade.ParseAction(kind, []byte(body)); err == nil {
			t.Errorf("%s accepted %.120s", kind, body)
		}
	}
	if trade.IsAction("bid") {
		t.Fatal("unknown action")
	}
	reject("bid", `{"id":"t1"}`)
	for _, raw := range []string{`{}`, `{"id":null}`, `{"id":" "}`, `{"ID":"t1"}`, `{"id":"t1","\u0069d":"t2"}`, `{"id":"t1","target":"p"}`, `{"id":"t1"}{}`, `{"id":"t1"}` + strings.Repeat(" ", 1<<16)} {
		reject("tradeCancel", raw)
	}
	for _, n := range []string{"0", "-1", "1.0", "1e3", "9223372036854775808", "null", `"2"`} {
		reject("auctionBid", `{"id":"t1","price":`+n+`}`)
	}
	reject("auctionBid", `{"id":"t1"}`)
	reject("auctionBid", `{"price":2}`)
	reject("tradeAccept", `{"id":"t1","give":{"resources":[1,2,3,4,5,6,7]}}`)
	reject("tradeAccept", `{"id":"t1","give":{}}`)
	reject("tradeCreate", `{"target":"p"}`)
	reject("tradeCreate", `{"give":{"military":["1"]}}`)
	for _, want := range []string{`{"military":["1"]}`, `{"count":null}`, `{"count":-1}`, `{"count":1,"count":2}`} {
		reject("tradeCreate", `{"target":"p","give":{"military":["1"]},"want":`+want+`}`)
	}
	for _, give := range []string{`{}`, `{"count":1}`, `{"military":[]}`, `{"military":["1","1"]}`, `{"military":["01"]}`, `{"military":["0"]}`, `{"military":["p:1"]}`, `{"military":[1]}`, `{"military":["18446744073709551616"]}`, `{"resources":[1,2]}`, `{"resources":[0,0,0,0,0,0,0]}`, `{"resources":[1,2,3,4,5,6,7,8]}`, `{"resources":[1,2,3,4,5,6,null]}`, `{"resources":[1,2,3,4,5,6,-1]}`} {
		reject("auctionCreate", `{"give":`+give+`}`)
	}
}

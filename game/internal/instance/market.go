package instance

import (
	"game/internal/economy"
	"game/internal/eventqueue"
	"game/internal/player"
	"game/internal/scheduler"
	"game/internal/trade"
	"math"
	"slices"
	"strconv"
	"time"
)

// Equal-time scheduler tasks sort by ID. Combat (game/window/) runs first.
const marketTask = "game/z-market"

func (i *GameInstance) TradeAction(gateway, user string, seq uint64, kind string, a trade.Action) (Update, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	route := i.players[user]
	if !i.acceptsInput() || gateway == "" || route.Gateway != gateway || i.gameplay[user].Status() != player.Active || seq == 0 || seq != route.Sequence+1 || i.revision == math.MaxUint64 {
		return Update{}, ErrInvalidState
	}
	err := i.transact(user, time.Now(), func(at time.Time) error {
		if !i.acceptsInput() {
			return ErrInvalidState
		}
		if err := i.editMarket(user, kind, a, at.UTC()); err != nil {
			return err
		}
		if err := i.advanceMarket(at.UTC()); err != nil {
			return err
		}
		route.Sequence = seq
		i.players[user] = route
		i.revision++
		return nil
	})
	if err != nil {
		return Update{}, err
	}
	return i.snapshotPlayers(), nil
}

func (i *GameInstance) debit(user string, b trade.Bundle) error {
	w := i.private.Wallets[user]
	for j, v := range b.Resources {
		if v != 0 && w.Resources.Spend(economy.ID(j+1), v) != nil {
			return ErrInvalidState
		}
	}
	i.private.Wallets[user] = w
	return nil
}

func (i *GameInstance) credit(user string, b trade.Bundle, at time.Time) error {
	w := i.private.Wallets[user]
	for j, v := range b.Resources {
		if v == 0 {
			continue
		}
		if j == 0 {
			if err := w.creditFood(v); err != nil {
				return err
			}
		} else if err := w.Resources.Add(economy.ID(j+1), v); err != nil {
			return err
		}
	}
	i.private.Wallets[user] = w
	if i.gameplay[user].Status() == player.Active {
		return i.syncFood(user, at)
	}
	return nil
}

func (i *GameInstance) editMarket(user, kind string, a trade.Action, at time.Time) error {
	m := &i.private.Market
	if kind == "systemSell" {
		return i.systemSell(user, a.Give, at)
	}
	if kind == "auctionCreate" || kind == "auctionBid" || kind == "auctionCancel" {
		return i.editAuction(user, kind, a, at)
	}
	if kind == "tradeCreate" {
		if !i.canChat(user, a.Target) || !a.Give.Valid(false) || !a.Want.Valid(true) {
			return ErrInvalidState
		}
		return i.enqueueMarket(eventqueue.Directed, []string{user, a.Target}, trade.Offer{Owner: user, Target: a.Target, Give: a.Give, Want: a.Want})
	}
	ev, ok := m.Queue.Find(a.ID)
	if !ok || ev.Kind != eventqueue.Directed {
		return ErrInvalidState
	}
	o := m.Offers[a.ID]
	if kind == "tradeCancel" && user == o.Owner {
		return i.refundOffer(ev, "cancelled", at)
	}
	if user != o.Target || ev.StartedAt.IsZero() || !at.Before(ev.Deadline) || !i.canChat(user, o.Owner) {
		return ErrInvalidState
	}
	if kind == "tradeReject" {
		return i.refundOffer(ev, "rejected", at)
	}
	if kind != "tradeAccept" {
		return ErrInvalidState
	}
	if len(a.Give.Military) != o.Want.Count {
		return ErrInvalidState
	}
	if err := i.transferUnits(user, o.Owner, a.Give.Military, "", at); err != nil {
		return err
	}
	if err := i.transferUnits(o.Owner, user, o.Give.Military, a.ID, at); err != nil {
		return err
	}
	if err := i.debit(user, o.Want); err != nil {
		return err
	}
	if err := i.credit(o.Owner, o.Want, at); err != nil {
		return err
	}
	if err := i.credit(user, o.Give, at); err != nil {
		return err
	}
	i.finishOffer(ev, "accepted", at)
	return nil
}
func (i *GameInstance) enqueueMarket(kind eventqueue.Kind, users []string, o trade.Offer) error {
	m := &i.private.Market
	if o.Give.Count != 0 || len(o.Want.Military) != 0 {
		return ErrInvalidState
	}
	if _, err := i.checkUnits(o.Owner, o.Give.Military, ""); err != nil {
		return err
	}
	o.Give.Military = slices.Clone(o.Give.Military)
	if m.Serial == math.MaxUint64 {
		return ErrInvalidState
	}
	m.Serial++
	id := "t" + strconv.FormatUint(m.Serial, 10)
	if !m.Queue.Enqueue(eventqueue.Event{ID: id, Owner: o.Owner, Participants: users, Kind: kind}) {
		return ErrInvalidState
	}
	if err := i.debit(o.Owner, o.Give); err != nil {
		return err
	}
	if m.Offers == nil {
		m.Offers = map[string]trade.Offer{}
	}
	m.Offers[id] = o
	return nil
}
func (i *GameInstance) finishOffer(e eventqueue.Event, status string, at time.Time) {
	m := &i.private.Market
	m.Queue.Remove(e.ID)
	o := m.Offers[e.ID]
	delete(m.Offers, e.ID)
	for _, u := range e.Participants {
		m.Record([]string{u}, trade.Result{ID: e.ID, Status: status, At: at.UnixMilli(), Price: o.Price, Won: o.Bidder == u && status == "sold"})
	}
}
func (i *GameInstance) refundOffer(e eventqueue.Event, status string, at time.Time) error {
	o := i.private.Market.Offers[e.ID]
	if o.Bidder != "" {
		if err := i.credit(o.Bidder, foodLot(o.Price), at); err != nil {
			return err
		}
	}
	if err := i.credit(o.Owner, o.Give, at); err != nil {
		return err
	}
	i.finishOffer(e, status, at)
	return nil
}
func (i *GameInstance) marketDue() time.Time {
	var due time.Time
	for _, e := range i.private.Market.Queue.Events {
		if !e.Deadline.IsZero() && (due.IsZero() || e.Deadline.Before(due)) {
			due = e.Deadline
		}
	}
	return due
}
func (i *GameInstance) advanceMarket(at time.Time) error {
	m := &i.private.Market
	for _, e := range m.Queue.Clone().Events {
		if e.Deadline.IsZero() || e.Deadline.After(at) {
			continue
		}
		if err := i.expireOffer(e, at); err != nil {
			return err
		}
	}
	m.Queue.Advance(at)
	due := i.marketDue()
	if t, ok := i.tasks.Get(marketTask); ok {
		if t.Due.Equal(due) {
			return nil
		}
		if err := i.tasks.Cancel(marketTask); err != nil {
			return err
		}
	}
	if due.IsZero() {
		return nil
	}
	return i.tasks.Register(scheduler.Task{ID: marketTask, Type: "market", OwnerType: scheduler.Trade, OwnerID: "market", Interval: due.Sub(at)}, at)
}
func (i *GameInstance) releaseMarket(user string, eliminated bool, at time.Time) error {
	m := &i.private.Market
	if len(m.Queue.Events) == 0 {
		return nil
	}
	for _, e := range m.Queue.Clone().Events {
		o := m.Offers[e.ID]
		if o.Bidder == user {
			if err := i.withdrawBid(e, at); err != nil {
				return err
			}
		}
		if e.Owner == user || eliminated && o.Target == user {
			if err := i.refundOffer(e, "cancelled", at); err != nil {
				return err
			}
		}
	}
	if eliminated {
		for _, e := range m.Queue.DropParticipant(user) {
			if err := i.refundOffer(e, "cancelled", at); err != nil {
				return err
			}
		}
	}
	// Let the scheduler settle other battles at this same deadline first.
	if due := i.marketDue(); !due.IsZero() && !due.After(at) {
		return nil
	}
	return i.advanceMarket(at)
}

func (i *GameInstance) restoreMarket(expected map[string]bool) error {
	m := i.private.Market
	if !m.Queue.Valid() || len(m.Offers) != len(m.Queue.Events) {
		return ErrInvalidState
	}
	var prev uint64
	for _, e := range m.Queue.Events {
		n, err := strconv.ParseUint(e.ID[1:], 10, 64)
		if err != nil || n <= prev || n > m.Serial || e.ID != "t"+strconv.FormatUint(n, 10) {
			return ErrInvalidState
		}
		prev = n
		o := m.Offers[e.ID]
		if _, err := i.checkUnits(o.Owner, o.Give.Military, e.ID); err != nil || o.Give.Count != 0 || len(o.Want.Military) != 0 {
			return ErrInvalidState
		}
		if o.Owner != e.Owner || !o.Give.Valid(false) || !o.Want.Valid(true) {
			return ErrInvalidState
		}
		if e.Kind == eventqueue.Auction {
			if !i.validateAuction(e, o) {
				return ErrInvalidState
			}
			continue
		}
		if o.Price != 0 || o.Bidder != "" || e.Kind != eventqueue.Directed || e.Participants[0] != o.Owner || e.Participants[1] != o.Target || !i.activePair(o.Owner, o.Target) {
			return ErrInvalidState
		}
		if _, ok := i.private.Contacts.Find(o.Owner, o.Target); !ok {
			return ErrInvalidState
		}
	}
	for u, list := range m.History {
		if _, ok := i.players[u]; !ok || len(list) > 16 {
			return ErrInvalidState
		}
	}
	due := i.marketDue()
	if due.IsZero() && len(m.Offers) > 0 {
		return ErrInvalidState
	}
	if !due.IsZero() {
		t, ok := i.tasks.Get(marketTask)
		if !ok || !t.Due.Equal(due) || t.Type != "market" || t.OwnerType != scheduler.Trade || t.OwnerID != "market" || t.Recurring || t.Paused {
			return ErrInvalidState
		}
		expected[marketTask] = true
	}
	return nil
}

package instance

import (
	"game/internal/economy"
	"game/internal/eventqueue"
	"game/internal/player"
	"game/internal/trade"
	"slices"
	"time"
)

func foodLot(n int64) trade.Bundle { return trade.Bundle{Resources: economy.Inventory{n}} }
func (i *GameInstance) auctionUsers() []string {
	var users []string
	for u, p := range i.gameplay {
		if p.Status() == player.Active {
			users = append(users, u)
		}
	}
	slices.Sort(users)
	return users
}
func (i *GameInstance) editAuction(user, kind string, a trade.Action, at time.Time) error {
	m := &i.private.Market
	if kind == "auctionCreate" {
		if i.private.Life[user].Shortages == 0 || !a.Give.Valid(false) || a.Give.Resources[0] != 0 || a.Price != 0 {
			return ErrInvalidState
		}
		return i.enqueueMarket(eventqueue.Auction, i.auctionUsers(), trade.Offer{Owner: user, Give: a.Give})
	}
	e, ok := m.Queue.Find(a.ID)
	if !ok || e.Kind != eventqueue.Auction || !slices.Contains(e.Participants, user) {
		return ErrInvalidState
	}
	o := m.Offers[a.ID]
	if kind == "auctionCancel" && user == o.Owner && o.Bidder == "" {
		return i.refundOffer(e, "cancelled", at)
	}
	if kind != "auctionBid" || user == o.Owner || a.Price < 1 || a.Price < o.Price || !m.Queue.ResetAuction(a.ID, at) {
		return ErrInvalidState
	}
	// Exact server-time ties use one stable ranking for the entire round.
	if a.Price == o.Price {
		if !at.Equal(o.BidAt) || !trade.Precedes(i.worldRecord.Seed, a.ID, o.Round, user, o.Bidder) {
			return ErrInvalidState
		}
	} else {
		o.Round++
	}
	cost := a.Price
	if o.Bidder == user {
		cost -= o.Price
	}
	if err := i.debit(user, foodLot(cost)); err != nil {
		return err
	}
	if o.Bidder != "" && o.Bidder != user {
		if err := i.credit(o.Bidder, foodLot(o.Price), at); err != nil {
			return err
		}
	}
	o.Price, o.Bidder, o.BidAt = a.Price, user, at
	m.Offers[a.ID] = o
	return nil
}
func (i *GameInstance) expireOffer(e eventqueue.Event, at time.Time) error {
	o := i.private.Market.Offers[e.ID]
	if e.Kind == eventqueue.Directed {
		return i.refundOffer(e, "expired", at)
	}
	if o.Bidder == "" {
		return i.refundOffer(e, "unsold", at)
	}
	if err := i.transferUnits(o.Owner, o.Bidder, o.Give.Military, e.ID, at); err != nil {
		return err
	}
	if err := i.credit(o.Owner, foodLot(o.Price), at); err != nil {
		return err
	}
	if err := i.credit(o.Bidder, o.Give, at); err != nil {
		return err
	}
	i.finishOffer(e, "sold", at)
	return nil
}
func (i *GameInstance) validateAuction(e eventqueue.Event, o trade.Offer) bool {
	if !slices.Equal(e.Participants, i.auctionUsers()) || o.Target != "" || o.Give.Resources[0] != 0 || o.Want.Valid(false) || o.Want.Count != 0 || e.StartedAt.IsZero() && i.private.Life[o.Owner].Shortages == 0 {
		return false
	}
	if o.Bidder == "" {
		return o.Price == 0 && o.BidAt.IsZero()
	}
	return o.Price > 0 && o.Round > 0 && o.Bidder != o.Owner && slices.Contains(e.Participants, o.Bidder) && !e.StartedAt.IsZero() && !o.BidAt.Before(e.StartedAt) && o.BidAt.Add(eventqueue.AuctionDuration).Equal(e.Deadline)
}

// A queued auction loses eligibility on recovery. Already open auctions keep
// their window. A queued auction holds no food and has no bid to refund.
func (i *GameInstance) cancelRecoveredAuction(user string, at time.Time) error {
	for _, e := range i.private.Market.Queue.Events {
		if e.Kind == eventqueue.Auction && e.Owner == user && e.StartedAt.IsZero() {
			if err := i.refundOffer(e, "cancelled", at); err != nil {
				return err
			}
			// A remaining active event expires before any newly eligible trade.
			if d := i.marketDue(); !d.IsZero() && d.After(at) {
				i.private.Market.Queue.Advance(at)
			}
			return nil
		}
	}
	return nil
}
func (i *GameInstance) withdrawBid(e eventqueue.Event, at time.Time) error {
	m := &i.private.Market
	o := m.Offers[e.ID]
	bidder, price := o.Bidder, o.Price
	o.Bidder, o.Price, o.BidAt = "", 0, time.Time{}
	m.Offers[e.ID] = o
	if err := i.credit(bidder, foodLot(price), at); err != nil {
		return err
	}
	for j, v := range m.Queue.Events {
		if v.ID == e.ID {
			m.Queue.Events[j].Deadline = at.Add(eventqueue.AuctionDuration)
			return nil
		}
	}
	return ErrInvalidState
}

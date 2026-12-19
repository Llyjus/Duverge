package instance

import (
	"game/internal/trade"
	"maps"
	"slices"
	"time"
)

func (i *GameInstance) offered(id string) bool {
	for _, o := range i.private.Market.Offers {
		for _, local := range o.Give.Military {
			if id == o.Owner+":"+local {
				return true
			}
		}
	}
	return false
}
func (i *GameInstance) checkUnits(user string, local []string, except string) ([]string, error) {
	if len(local) == 0 {
		return nil, nil
	}
	ids := make([]string, len(local))
	for j, n := range local {
		id := user + ":" + n
		if i.battleLocked(id) {
			return nil, ErrInvalidState
		}
		for key, o := range i.private.Market.Offers {
			if key != except && o.Owner == user && slices.Contains(o.Give.Military, n) {
				return nil, ErrInvalidState
			}
		}
		ids[j] = id
	}
	// Check on a copy, keeping the seller's roster and upkeep until settlement.
	s := i.gameplay[user]
	if err := s.RemoveMilitary(ids); err != nil {
		return nil, err
	}
	return ids, nil
}
func (i *GameInstance) transferUnits(from, to string, local []string, except string, at time.Time) error {
	if len(local) == 0 {
		return nil
	}
	ids, err := i.checkUnits(from, local, except)
	if err != nil {
		return err
	}
	if err = i.accrueFood(from, at); err != nil {
		return err
	}
	seller := i.gameplay[from]
	units, err := seller.ExportMilitary(ids)
	if err != nil {
		return err
	}
	i.gameplay[from] = seller
	upkeep := i.private.Consumption[from]
	upkeep.Characters = maps.Clone(upkeep.Characters)
	for _, id := range ids {
		delete(upkeep.Characters, id)
	}
	i.private.Consumption[from] = upkeep
	if to == "" {
		return nil
	}
	if err = i.accrueFood(to, at); err != nil {
		return err
	}
	buyer := i.gameplay[to]
	if err = buyer.ImportMilitary(units); err != nil {
		return err
	}
	i.gameplay[to] = buyer
	return nil
}

func (i *GameInstance) systemSell(user string, b trade.Bundle, at time.Time) error {
	price, ok := b.RecoveryPrice()
	if !ok {
		return ErrInvalidState
	}
	if err := i.debit(user, b); err != nil {
		return err
	}
	if err := i.transferUnits(user, "", b.Military, "", at); err != nil {
		return err
	}
	if err := i.credit(user, foodLot(price), at); err != nil {
		return err
	}
	i.private.Market.Record([]string{user}, trade.Result{ID: "system", Status: "sold", At: at.UnixMilli(), Price: price})
	return nil
}

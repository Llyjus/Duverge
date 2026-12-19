package instance

import (
	"crypto/sha256"
	"encoding/json"
	"game/internal/character"
	"game/internal/player"
	"game/internal/recruitment"
	"game/internal/trade"
	"game/internal/visibility"
	"strings"
	"time"
)

type View struct {
	Revision uint64         `json:"revision"`
	Viewer   string         `json:"viewer_id"`
	Target   string         `json:"target_id"`
	Fields   map[string]any `json:"view"`
}
type incomeView struct {
	recruitment.Account
	Interval int64 `json:"interval_ms"`
	Next     int64 `json:"next_at_unix_ms"`
	Paused   bool  `json:"paused"`
}
type roleView struct {
	ID         string           `json:"id"`
	TemplateID string           `json:"template_id"`
	Status     character.Status `json:"status"`
	Modifier   character.Points `json:"modifier"`
}

func (i *GameInstance) View(viewer, target string) (View, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	if _, ok := i.players[viewer]; !ok {
		return View{}, false
	}
	if _, ok := i.players[target]; !ok {
		return View{}, false
	}
	return i.viewLocked(viewer, target, time.Now()), true
}
func (i *GameInstance) viewLocked(viewer, target string, now time.Time) View {
	allowed := i.private.Grants.Allowed(viewer, target, now)
	fields := map[string]any{}
	s, w := i.gameplay[target], i.private.Wallets[target]
	group := func(name string, first visibility.Mask, names []string, values []int64) {
		var out map[string]int64
		for j, key := range names {
			if allowed&(first<<j) != 0 {
				if out == nil {
					out = map[string]int64{}
				}
				out[key] = values[j]
			}
		}
		if out != nil {
			fields[name] = out
		}
	}
	group("resources", visibility.Food, []string{"food", "origin_ore", "crystal_ore", "tier1_core", "tier2_core", "tier3_core", "mana_stone"}, w.Resources[:])
	i.foodFields(target, allowed, fields)
	if viewer == target {
		i.battleFields(viewer, fields)
		if offers := i.offerViews(viewer); len(offers) > 0 {
			fields["offers"] = offers
		}
		if results := i.private.Market.History[viewer]; len(results) > 0 {
			fields["trade_results"] = append([]trade.Result(nil), results...)
		}
		if contacts := i.contactViews(viewer); len(contacts) > 0 {
			fields["contacts"] = contacts
		}
	}
	if allowed&visibility.Recruitment != 0 {
		t, ok := i.tasks.Get(incomePrefix + target)
		v := incomeView{Account: w.Recruitment, Interval: t.Interval.Milliseconds(), Paused: !ok || t.Paused}
		if !v.Paused {
			v.Next = t.Due.UnixMilli()
		}
		if viewer == target {
			fields["recruitment"] = v
		} else {
			fields["recruitment"] = map[string]int64{"balance": w.Recruitment.Balance}
		}
	}
	a := s.Attributes()
	pop, pow := a.Population, a.Power
	names := []string{"military", "production", "exploration"}
	group("population", visibility.MilitaryPopulation, names, []int64{int64(pop.Military), int64(pop.Production), int64(pop.Exploration)})
	group("power", visibility.MilitaryPower, names, []int64{int64(pow.Military.Effective), int64(pow.Production.Effective), int64(pow.Exploration.Effective)})
	if viewer != target {
		i.workerFields(viewer, target, allowed, fields)
		state := i.private.Life[target].State
		if allowed&visibility.WaterStatus != 0 {
			fields["water_status"] = state.Name()
		}
		if allowed&visibility.Famine != 0 {
			fields["famine"] = famineView(state)
		}
	}
	if viewer == target {
		if l := i.private.Lineup; l.Mode != "" {
			fields["game_mode"] = l.Mode
			fields["team_id"] = l.Team(viewer)
			if teammate := l.Partner(viewer); teammate != "" {
				fields["teammate_id"] = teammate
				fields["map_shared"] = i.ally(viewer) != "" && i.gameplay[teammate].Status() == player.Active
			}
		}
		fields["base_hp"] = s.BaseHP()
		if len(i.private.Eliminations) > 0 {
			fields["eliminations"] = append([]Elimination(nil), i.private.Eliminations...)
			fields["alive_count"] = len(i.players) - len(i.private.Eliminations)
			fields["status"] = s.Status()
		}
		fields["base_max_hp"] = s.MaxBaseHP()
		fields["base_defense"] = s.BaseDefense()
	}
	if allowed&visibility.Technology != 0 {
		state := i.private.Technologies[target]
		if viewer == target {
			fields["technology"] = state.Clone()
		} else {
			// A technology grant does not confer inventory or spending history.
			fields["technology"] = map[string]int{"level": state.Level}
		}
	}
	if allowed&visibility.Preset != 0 {
		fields["preset"] = s.Loadout().Templates()
	}
	if allowed&visibility.Characters != 0 {
		roster := s.Roster()
		roles := make([]roleView, len(roster))
		for j, c := range roster {
			roles[j] = roleView{strings.TrimPrefix(c.ID, target+":"), c.Template.ID, c.Status, c.Modifier}
		}
		fields["characters"] = roles
	}
	return View{i.private.Revision, viewer, target, fields}
}

type Delivery struct {
	Gateway, Instance, Viewer, Topic string
	Payload                          []byte
}
type Sender func(Delivery)
type dispatch struct {
	claims []claimNotice
	send   Sender
	ready  map[string]uint64
	dirty  chan struct{}
}

// EnableViews is called after the join response. Coalesce pending changes
// while the transport is busy. No stream operation holds the simulation lock.
func (i *GameInstance) EnableViews(user, gateway string, send Sender) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if gateway == "" || i.players[user].Gateway != gateway || send == nil {
		return
	}
	if i.dispatch == nil {
		i.dispatch = &dispatch{send: send, ready: map[string]uint64{}, dirty: make(chan struct{}, 1)}
		go i.publish(i.dispatch)
	}
	i.dispatch.ready[user] = i.private.Revision
	i.notifyLocked()
}
func (i *GameInstance) notifyLocked() {
	if i.dispatch != nil {
		select {
		case i.dispatch.dirty <- struct{}{}:
		default:
		}
	}
}

func (i *GameInstance) publish(d *dispatch) {
	type pair struct{ viewer, target string }
	type fingerprint struct {
		session uint64
		sum     [32]byte
	}
	sent := map[pair]fingerprint{}
	spectators := map[string][2]uint64{}
	sentMarkets := map[[2]string]marketFingerprint{}
	sentContacts := map[string][2]uint64{}
	sentMaps := map[string]sentMap{}
	sentProduction := map[string]productionKey{}
	sentSurvival := map[string]survivalKey{}
	sentExploration := map[string]explorationKey{}
	for {
		select {
		case <-i.ctx.Done():
			return
		case <-d.dirty:
		}
		i.mu.RLock()
		var pairs []pair
		var viewers []string
		for viewer := range d.ready {
			viewers = append(viewers, viewer)
			for target := range i.players {
				pairs = append(pairs, pair{viewer, target})
			}
		}
		i.mu.RUnlock()
		i.publishClaims(d)
		for _, viewer := range viewers {
			i.publishSpectator(d, viewer, spectators)
			i.publishContacts(d, viewer, sentContacts)
			i.publishMarket(d, viewer, sentMarkets)
			i.mu.RLock()
			dead := i.gameplay[viewer].Status() == player.Eliminated
			i.mu.RUnlock()
			if dead {
				continue
			}
			i.publishMap(d, viewer, sentMaps)
			i.publishExploration(d, viewer, sentExploration)
			i.publishSurvival(d, viewer, sentSurvival)
			i.publishProduction(d, viewer, sentProduction)
		}
		for _, p := range pairs {
			i.mu.RLock()
			session, ok := d.ready[p.viewer]
			gateway := i.players[p.viewer].Gateway
			v := i.viewLocked(p.viewer, p.target, time.Now())
			i.mu.RUnlock()
			if !ok {
				continue
			}
			raw, err := json.Marshal(v.Fields)
			if err != nil {
				continue
			}
			fp := fingerprint{session, sha256.Sum256(raw)}
			if sent[p] == fp {
				continue
			}
			payload, err := json.Marshal(v)
			if err != nil {
				continue
			}
			topic := "playerViewUpdate"
			if p.target == p.viewer {
				topic = "privateStateUpdate"
			}
			i.mu.RLock()
			valid := d.ready[p.viewer] == session && v.Revision == i.private.Revision && i.acceptsInput()
			i.mu.RUnlock()
			if !valid {
				continue
			}
			d.send(Delivery{gateway, i.id, p.viewer, topic, payload})
			sent[p] = fp
		}
	}
}

package diplomacy

// TradeException is supplied only by trusted rules (e.g. a future bounty).
// It cannot authorize chat, create contacts or change the teams.
type TradeException interface {
	AllowUncontactedTrade(from, to string) bool
}

func (c Contacts) AllowsTrade(from, to string, exception TradeException) bool {
	if from == "" || to == "" || from == to {
		return false
	}
	if _, ok := c.Find(from, to); ok {
		return true
	}
	return exception != nil && exception.AllowUncontactedTrade(from, to)
}

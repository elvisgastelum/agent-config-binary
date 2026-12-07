package tuiapp

// registered holds the flows other packages plug into menu entries by ID, so a flow package
// can import this one without this one importing it.
var registered = map[string]func(env *Env) Flow{}

// RegisterFlow opens open for the menu entry with id when the entry has no Open of its own.
// Flow packages call it from init; a later call for the same id replaces the earlier one.
func RegisterFlow(id string, open func(env *Env) Flow) { registered[id] = open }

// opener is the entry's Open, else the flow registered for its ID, else nil.
func opener(e Entry) func(env *Env) Flow {
	if e.Open != nil {
		return e.Open
	}
	return registered[e.ID]
}

// startFlows are checked in registration order when the main menu opens; see RegisterStartFlow.
var startFlows []func(env *Env) Flow

// RegisterStartFlow adds a flow the main menu opens on start, before the menu shows, such as
// the Finish upgrade banner. open returns nil when it has nothing to show; the first non-nil
// one opens. Closing it (Back or a nil Flow) shows the menu. A standalone app never opens one.
func RegisterStartFlow(open func(env *Env) Flow) { startFlows = append(startFlows, open) }

// startFlow is the first registered start flow that has something to show, else nil.
func startFlow(env *Env) Flow {
	for _, open := range startFlows {
		if f := open(env); f != nil {
			return f
		}
	}
	return nil
}

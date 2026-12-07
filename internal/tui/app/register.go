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

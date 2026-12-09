package module

// All lists every native built-in module for this OS, in display order.
func All() []Module {
	return append(platform(), Go(), Node(), Python(), Rust(), Flutter(), Android(), Polyglot(), Docker(), Worktrees(), Desktop(), Agents())
}

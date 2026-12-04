package windowscallback

// Qualified reports whether the retained Windows desktop callback may be
// selected by setup and reported as navigation-capable.
//
// It stays false in shipped builds until the installed shipping cold-callback
// evidence is accepted (see PR 424). While it is false, Windows keeps the
// pre-callback behaviour: local routing is refused as an unsupported platform
// and no generation, registration or shortcut is ever created. Only tests of
// the callback itself set it.
var Qualified = false

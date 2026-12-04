package installruntime

import "github.com/777genius/agent-notifications/internal/windowscallback"

// The private lock-directory custody is part of the retained callback and is
// closed in shipped builds. These Windows tests exercise it directly.
func init() { windowscallback.Qualified = true }

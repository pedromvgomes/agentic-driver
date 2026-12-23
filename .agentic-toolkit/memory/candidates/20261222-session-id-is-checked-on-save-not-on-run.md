---
about: "Request.SessionID is checked as a plain name only by Driver.SaveSession; Driver.Run passes a resume id to the provider unchecked"
---

`Driver.SaveSession` refuses an id that does not match `plainSessionID`
(`source/agentic-driver/session.go`). `Driver.prepare` only asks for a `Resumer`
when `Request.SessionID` is set (`source/agentic-driver/driver.go`), so a
provider that builds a file path from a resume id has to check it itself.
`agentictest.StandIn.StreamCommand` joins it unchecked
(`source/agentic-driver/agentictest/standin.go`), accepted because only test
code supplies it.

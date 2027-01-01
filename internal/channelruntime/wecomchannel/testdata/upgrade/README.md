# State of a bound installation, as the Go transport's release wrote it

`wecom.json` is the protected state file of an installation that was paired and had one
conversation and one reminder target. It was written by the code of commit `8a84a627d` (the last
release whose WeCom socket was Go), through that release's own runtime on a fake socket: `/pair`,
the code entered and confirmed, one message answered, one job given the chat as its target.

Everything in it is made up for the fixture: the robot is `fixture-bot`, its secret
`fixture-secret`, the owner `fixture-owner` of `fixture-corp`. No key, token or identifier in it
was ever used with a service.

`TestUpgradeOfABoundInstallation` starts the current release on a copy of it and holds it to: no
pairing again, the same binding handle, epoch and reminder target, and the owner answered.

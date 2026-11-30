# Groundwork-Sim-Save-Editor

An offline save editor for Groundwork Simulator on Windows. Edit your cash balance, machine fuel, difficulty, and other fields in a `.groundwork-simulator` save, then export an edited copy.

- [Download the Windows editor](https://github.com/Set5dot0/Groundwork-Sim-Save-Editor/releases/latest)
- [Browse the full source and build instructions](source/)

## Groundwork Simulator 0.1.4.8

The editor supports Groundwork save formats 1 and 2. In the Windows 0.1.4.8 executable, the native format handlers for `GRNDW001` and `GRNDW002` have the same instruction sequences as 0.1.4.7 after accounting for relocated addresses.

The codec tests and an edit-and-export test with an existing format 2 save passed. A fresh 0.1.4.8 save and live game loading are still unverified. The editor exports to a separate file so you can keep your original save while testing.

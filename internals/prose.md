# Prose

The rules for text a user reads: an info line, an error, a warning, a hint, help, a README, a doc. Read before writing or rewording any. This file is edited only in devopsy-cli and copied into every repository with its Workflow.

- Text is written plainly, with no selling words, no bold lead-in on every bullet, no closing summary, no emoji and no "Note" asides: it reads as generated and buries the facts.
- Text uses the words of the tool it is about (for example ssh's public key, ssh-agent, an `IdentityFile` line), never words made up for it (for example a public half, a pair, an agent holds it): a reader knows the tool's words and has to decode new ones.
- A hint or a fix starts with what it is for (for example "to use it,", "it cannot log in yet:"), then says who does what as a person would say it aloud, never as a noun phrase with clauses trailing after it (for example "its public half for whoever holds the deploy user's key to add").
- Each line says first what its reader uses next (for example the file a command made, before its fingerprint).
- A line holds one point, and what explains it goes on a detail line below (for example a passphrase's cost under the notice that ssh-keygen asks for one), while details of the same thing stay on its line (for example a file's fingerprint).
- Text says each fact once, the shortest way its reader still follows, and cuts what the rest already implies (for example no reason in an error's line that its detail line gives, "as the deploy user" for a command run as that user, no "from the operator's machine" on a devopsy command).
- Messages of one kind say alike things alike (for example each refusal of a command names the action it refuses, never one its flag and another its effect).
- A fix or a hint covers every reader its message reaches, one who cannot run the command it offers included (for example "ask the server's admin" beside a command only the deploy user may run).
- A fix that has its reader edit what they typed names the word to change, as typed (for example "in place of devopsy-shop"), and says where it goes only when there is no such word.
- Text names a person by their role (for example the server's admin), never by what they hold or may do (for example whoever holds the deploy user's key).
- Text names each thing rather than pointing back to it through a chain of "its" (for example "its public half", "its address").
- Text names who acts and on what, with no "it" that could be two things (for example "the backup keeps the old key until the server restarts", not "it keeps it until it restarts").
- Messages for opposite outcomes differ in their main word (for example "paused" and "deleted", not "no longer active" and "not active anymore").

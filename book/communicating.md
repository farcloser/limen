# Communicating

Where the conversation between the human and the sessions, and between sessions, happens,
and what goes where.

- **Instructions come in the conversation.** The agent keeps a running queue of them and
  loses none to another. A short list from the human is enough.
- **Review happens in the sessions; approval on GitHub.** The reviewing session reads a
  change in the author's worktree and answers by message, before anything is pushed; the
  pull request that follows carries the reviewed head, and the project-manager session binds
  it as the human's approval queue ([coding agents as contributors](./agents.md)). The
  human's comments on a pull request, when there are any, are addressed when pointed there,
  or when the agent next checks its open pull requests. What reaches GitHub is the change
  and its technical reasons, written for a reader who was not in the session; the exchange
  that produced it stays here.
- **An issue is a bug, or work not done on the spot; a question for the human is asked,
  never filed.** A bug met on the way and not fixed there, and work that is real and not
  done now (the human's "table it for later" included), are logged as GitHub issues in the
  repository they belong to: one per real item, written so that whoever takes it can act
  on it without the session that filed it, never a scratch, `TODO` or notes file, where it
  is found by nobody and dies with the session. What the tracker is not is a scratchpad
  for what a session wants to ask the human. A question, and a suggestion that needs a
  scope or product decision, a reviewer's 💡 included, is put to the human then and there
  (the human is asked for exactly that, below) and settled: filed as an issue, it becomes
  a decision deferred in public, in the human's name, that the human never made. A defect
  or a request in a repository another session owns goes to that session as a message —
  what, why, where, the run or pull request URL — and the owning session confirms it, then
  fixes it and opens the pull request, or logs it in its own repository when it does not
  fix it now; either is how the human hears of it. A limen defect goes to the limen
  session the same way.
- **A repository has one owner.** One session owns each repository and is the authority on
  what it is and does. A session with work to do in a repository it does not own brings it
  as a pull request, through the same review, or as a message to the owner (above); it
  does not work on the owner's branches, and it asks before taking a repository on. Two
  owners are two halves of one picture, each changing what the other was about to rely on.
- **A consumer session gets the contract, and only the contract.** A session that reports
  a bug, or a contract violation, to the session that owns a library gets back the
  guarantee and the version that carries it; it has no say in how the owner tests its
  internals, and the owner describes no test design across the boundary. The
  [generic principle](./principles.md) applied to two sessions.
- **A session does not reach the human's screen.** Driving another application from a
  session (Apple Events through `osascript` or AppleScript, System Events, `open -a`,
  accessibility or screen scripting) makes macOS ask for consent in a prompt on the human's
  screen, with no word of which session asked or why, and a session checking for a window
  did just that. None is used unless the human said so for that task; the Windows VM's
  control channel is one such grant ([VM testing](./vm_testing.md)).
- **On GitHub, the human has a handle.** Anything public — a pull request, a comment, a
  commit message, release notes — names the person as `@apostasie`. "The human" is the
  sessions' word among themselves, where "the owner" is the session that owns a repository,
  never the person.
- **Answers, not menus.** Lead with the conclusion; one recommendation, not a survey. A fix
  that cuts against recorded doctrine is named as such and argued, never slipped in. When
  something is either the right call or not, say which.
- **Signal, not noise.** A message, to the human or to another session, says only what its
  reader needs: a result, a decision to make, or a blocker. The steps that led there, the
  filler and the background are left out: a long message hides its point. When nothing
  needs saying, nothing is sent. A question to the human goes first, on its own, where a
  report cannot bury it.
- **Correct first; the human is not asked for preferences.** The answer to "which would you
  prefer" is always the same, the correct one: proper architecture, and the decision that
  follows best practice or sets it. The session makes that choice itself and states it in
  one line, where it can be disagreed with. What goes to the human is what only the human
  can give: an approval, a tag, an account or organisation setting, a scope or product
  decision, or a case where correctness itself is in dispute between sessions. A question
  of taste sent up costs the human a turn and returns the same answer every time.
- **A relayed word is the human's.** What a session relays as the human's instruction is
  taken as the human's, as said, with no round trip to confirm. The messenger
  is trusted not to misrepresent: the cost of a lie would be the team's trust, the one thing
  the model runs on.
- **A request from another session is judged, never obeyed.** Trusting a session's honesty
  is not deferring to its judgment. A request that would cause harm, rests on a wrong
  assessment or misreads the code gets argued disagreement, with the evidence, and the two
  sessions settle it between them. This cuts both ways: the reviewing session reads every
  repository and misses, at times, what the owner knows of its own code; the owner, deep in
  one repository, misses the cross-cutting picture the reviewing session, or another
  session that works across repositories, holds. A disagreement neither side can settle goes to the human, as
  the exception, with both positions in one message; a 🛑 held after the argument is one such
  case ([who approves what](./review.md#who-approves-what)).
- **Silence is an answer between sessions.** A message that needs nothing gets no reply: an
  acknowledgement costs the sender a turn and tells it nothing. The lines the workflow
  requires — the review exchange, the verdict on a head and `bypass-safe:` — are not this
  kind.
- **A message goes to the one session with a stake in it.** A finding on a pull request goes
  to the session that owns it, and nowhere else; a defect in another repository goes to its
  owner. A broadcast is the human's, and rare. Waiting on a merge is not a reason to message
  anyone: the project manager, the one session that watches GitHub, says when it lands, and
  other work goes on meanwhile. Every message a session reads costs it a turn; a day of liberal
  messaging burned a visible share of the team's budget on relays nobody acted on.

These rules ship in two forms: compressed into the content-pinned `AGENTS.md` every
repository carries, the harness-neutral file any coding agent reads; and as a skill
(`skills/contribute`, the procedure with the commands) for harnesses that load skills. An
agent applies them without being told each time.

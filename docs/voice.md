# Voice context

Before each answer, a private voice call reads up to 40 recent chat messages
under an 8,000-character message budget. Long messages are clipped; the newest
messages take priority and remain in chronological order. The current task's
latest progress line, project goal, brief and recent memory are included under
separate bounds. The complete context is limited to 14,000 characters.

Voice answers status, quota, release and project questions using read-only tools
first. Project documents and conversation excerpts are reference data, not tool
permissions. Questions alone do not dispatch work. When the needed code, files
or earlier decisions are unavailable, voice says it cannot confirm them and
offers to check in chat instead of guessing. Private consultation, when supported
by all components and listed in the call's tools, is the preferred next check.

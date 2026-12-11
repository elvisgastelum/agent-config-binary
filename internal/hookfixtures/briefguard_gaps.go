package hookfixtures

// BriefGuardWindowsGaps lists the recorded brief-guard cases whose bash command or deny text
// carries a sandbox path. On Windows the guard fails open on C:/... paths in bash commands and
// prints resolved brief paths with backslashes, so the Linux-recorded result cannot be matched.
var BriefGuardWindowsGaps = map[string]bool{"068-decide": true, "069-decide": true, "070-decide": true, "071-decide": true, "072-decide": true, "073-decide": true, "074-decide": true, "075-decide": true, "076-decide": true, "077-decide": true, "078-decide": true, "079-decide": true, "080-decide": true, "081-decide": true, "082-decide": true, "083-decide": true, "087-decide": true, "088-decide": true, "089-decide": true, "091-decide": true, "099-decide": true, "106-decide": true, "107-decide": true, "108-decide": true, "109-decide": true, "110-decide": true, "136-decide": true, "137-spawn": true}

// BriefGuardWindowsGapReason is the skip reason for a BriefGuardWindowsGaps case.
const BriefGuardWindowsGapReason = "the brief guard does not recognise C:/... absolute paths in the recorded bash commands (it fails open) and formats resolved brief paths with backslashes, so the Linux-recorded deny/null result cannot be matched; product gap in the Windows path handling of brief-guard (RIG-111)"

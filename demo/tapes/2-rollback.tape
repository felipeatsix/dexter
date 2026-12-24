# Rollback a previous run: puts back what 1-edit-container.tape changed,
# through the same checks, dry run and confirmation.
Source tapes/common/settings.tape
Output out/rollback.mp4

Type "dexter"
Sleep 400ms
Enter
Wait+Screen /What do you want to do/
Sleep 2500ms
Down@250ms 6
Sleep 700ms
Enter

Wait+Screen /this run changed/
Sleep 2500ms
Enter

Wait+Screen /yes\/NO\/save/
Sleep 3500ms
Type "yes"
Sleep 600ms
Enter
Wait+Screen@3m /rolled out/
Sleep 4s

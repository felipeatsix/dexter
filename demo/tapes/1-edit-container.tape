# Workload · edit a container: a new image and a new variable, edited
# together in micro, checked, dry-run and applied in one patch and one rollout.
Source tapes/common/settings.tape
Output out/edit-container.gif
Output out/edit-container.mp4

Type "dexter"
Sleep 400ms
Enter
Wait+Screen /What do you want to do/
Sleep 2s
Down@300ms 4
Sleep 700ms
Enter

Wait+Screen /Namespace/
Sleep 800ms
Type "/shop"
Sleep 500ms
Enter
Wait+Screen /deployment\/api/
Sleep 1s
Enter

Wait+Screen /What do you want to edit/
Sleep 1s
Space
Sleep 400ms
Down
Sleep 400ms
Space
Sleep 1s
Enter

Wait+Screen /edit\.api\.yaml/
Sleep 1500ms
Ctrl+F
Type "1.27"
Enter
Sleep 500ms
Type "1.28"
Sleep 800ms
Ctrl+F
Type "env:"
Enter
Right
Enter
Type "  - name: FEATURE_X"
Enter
Type "  valueFrom:"
Enter
Type "  configMapKeyRef: {name: flags, key: FEATURE_X}"
Sleep 1500ms
Ctrl+S
Sleep 500ms
Ctrl+Q

Wait+Screen /yes\/NO\/save/
Sleep 3500ms
Type "yes"
Sleep 600ms
Enter
Wait+Screen@3m /rolled out/
Sleep 4s

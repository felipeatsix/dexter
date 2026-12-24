# Prometheus ConfigMap · remove scrape jobs: two jobs picked and removed,
# checked, applied, then Prometheus reloaded and read back.
Source tapes/common/settings.tape
Output out/remove-jobs.gif
Output out/remove-jobs.mp4

Type "dexter"
Sleep 400ms
Enter
Wait+Screen /What do you want to do/
Sleep 2s
Down@300ms 2
Sleep 700ms
Enter

Wait+Screen /Namespace/
Sleep 800ms
Type "/monitoring"
Sleep 500ms
Enter
Wait+Screen /in monitoring/
Sleep 1s
Enter

Wait+Screen /Select the jobs to remove/
Sleep 1200ms
Down@400ms 2
Space
Sleep 600ms
Down
Space
Sleep 1500ms
Enter

Wait+Screen /yes\/NO\/save/
Sleep 3500ms
Type "yes"
Sleep 600ms
Enter
Wait+Screen@1m /\[yes\/NO\]/
Sleep 2s
Type "yes"
Sleep 600ms
Enter
Wait+Screen@3m /✔ done/
Sleep 4s

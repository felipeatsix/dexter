package main

import (
	"fmt"
	"math/rand/v2"

	"github.com/felipeatsix/dexter/internal/ui"
)

// farewell is a goodbye line: the text, printed dim, then its emoji.
type farewell struct{ text, emoji string }

// farewells are said when you leave dexter from the home screen.
var farewells = []farewell{
	{"Achievement unlocked: changed prod, still employed.", "🏅"},
	{"Indentation: correct. Dignity: intact.", "📐"},
	{"Gone faster than a pod without a readiness probe.", "💨"},
	{"The cluster called: thanks for not using kubectl edit.", "📞"},
	{"Lunch break unlocked. The YAML errors stay between us.", "🍔"},
	{"No ConfigMaps were harmed in the making of this session.", "🎬"},
	{"May your rollouts be green and your pagers silent.", "🟢"},
	{"Go touch grass. The cluster will wait.", "🌱"},
	{"Leaving already? The YAML will miss you.", "🥲"},
	{"Exit code 0. Mood: 200 OK.", "✅"},
	{"Off you go, before someone asks for a quick change.", "🏃"},
	{"It's not DNS. It's never DNS. Unless it is.", "🔍"},
	{"Rollback ready, conscience clear.", "😇"},
	{"Your pods are in good hands. Probably.", "🤞"},
	{"Go hydrate, you earned it.", "💧"},
	{"Stand up and stretch, your spine called.", "🧘"},
	{"Careful hands, happy cluster.", "🫶"},
	{"kubectl apply -f a-well-deserved-break.yaml", "😴"},
	{"Another chore done the careful way. Smug mode: on.", "😎"},
	{"Logging off like a responsible adult.", "🎩"},
}

// dexterQuotes are the easter eggs: Dexter's Laboratory, which the name pays
// homage to.
var dexterQuotes = []farewell{
	{"Ahhh, what a fine day for SCIENCE!", "🔬"},
	{"Dee Dee, get out of my laboratory!", "🧪"},
	{"Oooh! What does THAT button do?", "🔴"},
	{"I'm not a cookie!", "🍪"},
	{"Excellent! My sneaky ways have put me in the lead!", "🏆"},
	{"Thank you, dark forces, oh, THANK YOU!", "🌩️"},
}

// dexterOdds is how often a farewell is a Dexter quote: 1 in dexterOdds.
const dexterOdds = 5

// pickFarewell returns a random farewell, now and then a Dexter quote.
func pickFarewell(r *rand.Rand) farewell {
	if r.IntN(dexterOdds) == 0 {
		return dexterQuotes[r.IntN(len(dexterQuotes))]
	}
	return farewells[r.IntN(len(farewells))]
}

// sayBye prints a random farewell.
func sayBye() {
	f := pickFarewell(rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))
	fmt.Println(ui.Dim.Render(f.text) + " " + f.emoji)
}

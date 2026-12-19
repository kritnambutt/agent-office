package voice

import (
	"os/exec"
	"regexp"
	"runtime"
	"strings"
)

// LanguagesEnv names the languages dictation listens for, as Whisper's codes ("th,en"), instead of
// the computer's own; "auto" lets Whisper pick from all of its languages.
const LanguagesEnv = "AGENT_OFFICE_DICTATION_LANGUAGES"

// Whisper tells the language from the first moments of a phrase, out of its 99, and a short one is
// easy to get wrong: a second of Thai can come out as Indonesian ("Aman banget."). So, the way
// Apple's dictation goes by your keyboards and Wispr Flow by the languages you tick, the ears
// listen only for the languages this computer is set up for: the Mac's preferred languages and its
// keyboards (anyone who types Thai has a Thai keyboard), and English, which every prompt has some of.

// keyboards maps a keyboard layout's first word, or an input method's name, to Whisper's code.
var keyboards = map[string]string{
	"thai": "th", "lao": "lo", "khmer": "km", "burmese": "my", "vietnamese": "vi", "japanese": "ja", "kotoeri": "ja",
	"korean": "ko", "chinese": "zh", "scim": "zh", "tcim": "zh", "pinyin": "zh", "arabic": "ar", "hebrew": "he",
	"persian": "fa", "russian": "ru", "ukrainian": "uk", "greek": "el", "hindi": "hi", "devanagari": "hi",
	"bengali": "bn", "tamil": "ta", "german": "de", "french": "fr", "spanish": "es", "italian": "it",
	"portuguese": "pt", "dutch": "nl", "swedish": "sv", "norwegian": "no", "danish": "da", "finnish": "fi",
	"polish": "pl", "czech": "cs", "turkish": "tr", "hungarian": "hu", "indonesian": "id", "malay": "ms",
}

var (
	quotedItem = regexp.MustCompile(`^"?([A-Za-z]{2,3})(?:[-_][A-Za-z0-9]+)*"?\s*,?\s*$`)
	layoutName = regexp.MustCompile(`"KeyboardLayout Name"\s*=\s*"?([^";]+)"?;`)
	inputMode  = regexp.MustCompile(`"(?:Input Mode|Bundle ID)"\s*=\s*"?([^";]+)"?;`)
)

// spokenOnMac is the languages a Mac is set up for: its preferred languages, then its keyboards.
func spokenOnMac(read func(args ...string) string) []string {
	var out []string
	for _, line := range strings.Split(read("-g", "AppleLanguages"), "\n") {
		if m := quotedItem.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			out = append(out, strings.ToLower(m[1]))
		}
	}
	sources := read("com.apple.HIToolbox", "AppleEnabledInputSources")
	for _, m := range layoutName.FindAllStringSubmatch(sources, -1) {
		if code := keyboards[strings.ToLower(strings.Fields(strings.ReplaceAll(m[1], "-", " "))[0])]; code != "" {
			out = append(out, code)
		}
	}
	for _, m := range inputMode.FindAllStringSubmatch(sources, -1) {
		name := strings.ToLower(m[1][strings.LastIndex(m[1], ".")+1:])
		for word, code := range keyboards {
			if strings.Contains(name, word) {
				out = append(out, code)
			}
		}
	}
	return out
}

func readDefaults(args ...string) string {
	out, err := exec.Command("defaults", append([]string{"read"}, args...)...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// SpokenLanguages is what dictation listens for: LanguagesEnv when it's set, else the computer's
// languages and English. Nothing (Whisper picks from all) for "auto", or off a Mac with no setting.
func SpokenLanguages(env func(string) string, mac func() []string) []string {
	var codes []string
	if v := strings.TrimSpace(env(LanguagesEnv)); v != "" {
		if strings.EqualFold(v, "auto") {
			return nil
		}
		codes = strings.FieldsFunc(strings.ToLower(v), func(r rune) bool { return r == ',' || r == ' ' })
	} else if mac != nil {
		codes = mac()
		if len(codes) == 0 {
			return nil
		}
		codes = append(codes, "en")
	}
	seen := map[string]bool{}
	var out []string
	for _, c := range codes {
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}

// macLanguages reads the Mac's settings, and is nil anywhere else.
func macLanguages() func() []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return func() []string { return spokenOnMac(readDefaults) }
}

// prompts start Whisper off in a language's own writing, with English words left as they are, as
// people mix them into prompts. Without one Whisper can write Thai speech in Latin letters.
var prompts = map[string]string{
	"th": "สวัสดีครับ ช่วยเปิดไฟล์ README แล้วแก้ bug ใน React component ให้หน่อย จากนั้นรัน test แล้วเปิด pull request นะครับ",
}

// pick is the language to hear a phrase in again, when Whisper's guess isn't one of the person's:
// the likeliest of theirs. "" when its guess is one of them, or it said no likelihoods.
func pick(langs []string, probs map[string]float64) string {
	if len(langs) == 0 || len(probs) == 0 {
		return ""
	}
	top, topP := "", -1.0
	for code, p := range probs {
		if p > topP {
			top, topP = code, p
		}
	}
	best, bestP := langs[0], -1.0
	for _, code := range langs {
		if code == top {
			return ""
		}
		if p, ok := probs[code]; ok && p > bestP {
			best, bestP = code, p
		}
	}
	return best
}

// names are Whisper's names for its languages, by code, as whisper-server says which it heard.
var names = map[string]string{
	"en": "english", "zh": "chinese", "de": "german", "es": "spanish", "ru": "russian", "ko": "korean", "fr": "french", "ja": "japanese", "pt": "portuguese", "tr": "turkish", "pl": "polish", "ca": "catalan", "nl": "dutch", "ar": "arabic", "sv": "swedish", "it": "italian", "id": "indonesian", "hi": "hindi", "fi": "finnish", "vi": "vietnamese", "he": "hebrew", "uk": "ukrainian", "el": "greek", "ms": "malay", "cs": "czech", "ro": "romanian", "da": "danish", "hu": "hungarian", "ta": "tamil", "no": "norwegian", "th": "thai", "ur": "urdu", "hr": "croatian", "bg": "bulgarian", "lt": "lithuanian", "la": "latin", "mi": "maori", "ml": "malayalam", "cy": "welsh", "sk": "slovak", "te": "telugu", "fa": "persian", "lv": "latvian", "bn": "bengali", "sr": "serbian", "az": "azerbaijani", "sl": "slovenian", "kn": "kannada", "et": "estonian", "mk": "macedonian", "br": "breton", "eu": "basque", "is": "icelandic", "hy": "armenian", "ne": "nepali", "mn": "mongolian", "bs": "bosnian", "kk": "kazakh", "sq": "albanian", "sw": "swahili", "gl": "galician", "mr": "marathi", "pa": "punjabi", "si": "sinhala", "km": "khmer", "sn": "shona", "yo": "yoruba", "so": "somali", "af": "afrikaans", "oc": "occitan", "ka": "georgian", "be": "belarusian", "tg": "tajik", "sd": "sindhi", "gu": "gujarati", "am": "amharic", "yi": "yiddish", "lo": "lao", "uz": "uzbek", "fo": "faroese", "ht": "haitian creole", "ps": "pashto", "tk": "turkmen", "nn": "nynorsk", "mt": "maltese", "sa": "sanskrit", "lb": "luxembourgish", "my": "myanmar", "bo": "tibetan", "tl": "tagalog", "mg": "malagasy", "as": "assamese", "tt": "tatar", "haw": "hawaiian", "ln": "lingala", "ha": "hausa", "ba": "bashkir", "jw": "javanese", "su": "sundanese", "yue": "cantonese",
}

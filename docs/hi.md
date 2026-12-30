# Warigari · हिन्दी

[English](../README.md) · [한국어](ko.md) · [简体中文](zh-Hans.md) · [हिन्दी](hi.md) · [Español](es.md) · [Français](fr.md) · [इंस्टॉल](install.md) · [UI गाइड](ui-guide.md) · [CLI अनुबंध](contracts/cli.md) · [डिवाइस माइग्रेशन](device-migration.md) · [ऑटोमेशन](automation-guide.md) · [योगदान](../CONTRIBUTING.md)

Warigari डेवलपर के प्रोजेक्ट फ़ोल्डर लेआउट को कई मशीनों के बीच पोर्टेबल रखता है। यह लोकल फ़ोल्डर स्कैन करता है, मौजूदा फ़ाइलों को ओवरराइट किए बिना Git रिपॉज़िटरी व्यवस्थित करता है, निजी GitHub रिपॉज़िटरी या ऑफ़लाइन पैकेज से कैटलॉग सिंक करता है, और समीक्षित योजनाओं के ज़रिये दूसरी मशीन पर वर्कस्पेस बहाल करता है।

वर्तमान संस्करण: `v1.43.0` (MIT)। समर्थित प्लेटफ़ॉर्म: Linux, macOS और Windows (x64, ARM64)।

## मुख्य सुविधाएँ

- **वर्कस्पेस और खोज** — प्रति डिवाइस डिफ़ॉल्ट के साथ कई वर्कस्पेस; स्कैन प्रत्येक Git रिपॉज़िटरी पर रुकता है, `.warigariignore` का पालन करता है और GitHub (फ़ोर्क सहित) व GitLab.com चेकआउट पंजीकृत कर सकता है।
- **सुरक्षित लोकल प्रबंधन** — कैटेगरी/रिपॉज़िटरी मूव, फ़ाइल सुरक्षित रखते हुए हटाना, पुनर्स्थापित करने योग्य क्वारंटाइन, प्लेसमेंट टकराव समाधान, और रिज़्यूम/रद्द समर्थन वाला ऑपरेशन इतिहास; मौजूदा फ़ोल्डर कभी ओवरराइट नहीं होते।
- **Git संचालन** — चयनात्मक और बैच `status`, `clone`, `fetch`, केवल fast-forward `pull` और सामान्य `push`, तथा पहली प्रकाशन समीक्षा; force-push, ऑटो stash, ऑटो merge या ऑटो rebase नहीं होता।
- **कैटलॉग सिंक और हैंडऑफ़** — निजी GitHub रिपॉज़िटरी से मैनुअल अपलोड/डाउनलोड, ऑटो डाउनलोड, वैकल्पिक ऑटो अपलोड, टकराव समीक्षा, वर्क सेशन और सटीक कमिट पर पिन किए गए साझा रिस्टोर प्रोफ़ाइल।
- **डिवाइस सेटअप और ऑफ़लाइन ट्रांसफ़र** — रिज़्यूमेबल सेटअप (128 के समूहों में 2,048 तक प्रोजेक्ट), वर्कस्पेस स्वास्थ्य और लोकेशन तुलना, विफल प्रोजेक्ट दोबारा आज़माने वाले अपडेट चेक, `.repos` आयात/निर्यात और पूर्ण या इंक्रीमेंटल ऑफ़लाइन Git ट्रांसफ़र ZIP।
- **एनवायरनमेंट और क्रेडेंशियल वॉल्ट** — रनटाइम जाँच (`node`, `python`, `bun`, `go`), पृथक `mise` इंस्टॉल, `.warigari-environment.json` सक्रियण (`environment shell`/`exec`), और OS क्रेडेंशियल स्टोर आधारित एन्क्रिप्टेड वॉल्ट।
- **CLI, लोकल UI और ऑटोमेशन** — समतुल्य `wrgr`/`warigari` कमांड, बंडल्ड Svelte वेब UI (`wrgr ui`, `en`, `ko`, `zh-Hans`, `hi`, `es`, `fr` समर्थन), स्कीमा-आधारित सख्त JSON अनुरोध और सत्यापित npm/pnpm/Bun व आर्चिव अपग्रेड।

अनकमिटेड फ़ाइलों का मशीनों के बीच ट्रांसफ़र दायरे से बाहर है।

## इंस्टॉल और सोर्स से चलाना

GitHub Releases के डायरेक्ट आर्चिव का उपयोग करें या सोर्स से बिल्ड करें। ग्लोबल पैकेज लॉन्चर के लिए Node.js `>=24` आवश्यक है; डायरेक्ट ZIP निष्पादन फ़ाइल में UI शामिल है और इसे Node.js या Go की आवश्यकता नहीं है। Git और `gh` केवल Git/GitHub कार्यों के लिए आवश्यक हैं।

```sh
# अपडेट जाँच और अपग्रेड
wrgr upgrade --check
wrgr upgrade --yes

# सोर्स से बिल्ड (आवश्यक: Go 1.27.5, Node.js >=24, Bun 1.4.5)
bun install --frozen-lockfile
bun run build
bun run cli version --json
bun run cli ui
```

हेडलेस उपयोग के लिए `bun run cli ui --no-open` चलाएँ और टर्मिनल में छपी निजी लॉन्च फ़ाइल खोलें (इसे साझा न करें)। विवरण के लिए [install.md](install.md) देखें।

## सामान्य वर्कफ़्लो

```sh
# वर्कस्पेस और स्कैन
bun run cli workspace create --name Default --root /absolute/existing/projects --plan --json
bun run cli plan apply plan_<uuid> --json --non-interactive
bun run cli scan --workspace ws_<uuid> --json

# सिंक और बहाली
bun run cli sync connect --repository owner/private-catalog --plan --json
bun run cli sync upload --plan --json
bun run cli sync download --plan --json
bun run cli workspace attach --workspace ws_<uuid> --root /absolute/existing/projects --plan --json

# सेटअप, अपडेट, स्वास्थ्य जाँच और ऑफ़लाइन ट्रांसफ़र
wrgr setup inspect --json
wrgr workspace update -w ws_<uuid> --check --json
wrgr workspace health --workspace ws_<uuid> --locations --json
wrgr transfer export --workspace ws_<uuid> --repo repo_<uuid> --output dev.warigari --json
wrgr environment inspect --workspace ws_<uuid> --repo repo_<uuid> --json

# JSON ऑटोमेशन
bun run cli schema --json --non-interactive
bun run cli request --file request.json --json --non-interactive
```

## सत्यापन और दस्तावेज़

```sh
bun run check
bun run test
bunx playwright install chromium
bun run test:e2e
```

सभी स्वचालित जाँच अस्थायी फ़ोल्डर और लोकल Git ट्रांसपोर्ट का उपयोग करती हैं। विस्तृत जानकारी के लिए [अंग्रेज़ी README](../README.md), [UI गाइड](ui-guide.md), [CLI अनुबंध](contracts/cli.md), [डिवाइस माइग्रेशन](device-migration.md) और [ऑटोमेशन गाइड](automation-guide.md) देखें। लाइसेंस: [MIT](../LICENSE)।

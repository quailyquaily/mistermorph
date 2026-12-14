# Google Play Listing

The text, images and answers for the Google Play page of **Morph**, the Android app. Paste them into the Play Console when you set up the app (see [Android Release](android_release.md), Part 6). The text follows [iOS App Store Listing](ios_app_store_listing.md), changed for Android.

## Name and short description

The store name stays `Morph - AI Agent`, as on the App Store. Google Play has no keywords field: search reads the name and the descriptions.

| Field | Limit | Text |
| --- | --- | --- |
| App name | 30 characters | Morph - AI Agent |
| Short description | 80 characters | Your self-hosted AI agent: chat, run tasks and plan, on a server you control. |

## Full description

Paste the text below as it stands. It is about 1,500 of the 4,000 characters allowed. It says up front that the app needs a server, so reviewers know to use the demo server from **App access**.

```text
Morph is the Android app for Mister Morph, an open-source AI agent you run on your own computer or server. The app connects to your agent and lets you work with it from anywhere.

Morph needs a Mister Morph server. Install Mister Morph on a Mac, Linux or Windows machine (mistermorph.com/downloads), start its Console, then sign in from the app with the server's address, or scan the QR code it shows.

What you can do

• Chat with your agent in topics, each with its own history and workspace
• Use Solo: one conversation where the agent answers, recalls what you discussed, or starts work in its own topic
• Follow runs as they happen: the tools the agent calls, the files it writes, and what it is waiting on
• Send photos, and save the files the agent makes to your phone
• Speak instead of typing, when your server has a transcription model
• Get a notification when a task in one of your topics finishes or fails
• Plan with todos and scheduled jobs, and see when each one ran
• Review memories, skills, contacts, logs and usage
• Change settings, models and integrations without a terminal

Your server, your data

The app talks only to the server you sign in to. Your messages, files and keys stay on that server and go to the model providers you configure there. Morph has no account system of its own, no ads and no analytics.

Open source

Mister Morph is open source on GitHub (quailyquaily/mistermorph). The same agent also runs as a desktop app, a command-line tool, and on Telegram, Slack, LINE and Lark.
```

The App Store text says "Send photos and files"; the Android app attaches only images so far ([App](app.md)), so this one says photos.

Add a Japanese translation of the name, the short description and the full description under **Main store listing** → **Manage translations**, since the company is Japanese and Japan is likely the first market.

## Graphics

| Asset | Required | Size | Source |
| --- | --- | --- | --- |
| App icon | Yes | 512 × 512 PNG, up to 1 MB | `web/console-nsh/ios/AppIcon-1024.png` scaled down (below). It is a full square without rounded corners, which is what Play wants: Play rounds the corners itself. |
| Feature graphic | Yes | 1024 × 500 JPEG or 24-bit PNG, no transparency | None yet |
| Phone screenshots | 2 to 8 | JPEG or 24-bit PNG, each side 320 to 3,840 pixels, the long side at most twice the short one | None yet. Take them on a phone running the internal testing build (**Power** + **Volume down**). Portrait 1080 × 1920 or larger lets Play show them in more places. |
| Tablet screenshots | No | The same rules | Only if you want the app shown to tablets |

The icon, from the repository's root:

```bash
python3 -c "from PIL import Image; Image.open('web/console-nsh/ios/AppIcon-1024.png').convert('RGB').resize((512, 512), Image.LANCZOS).save('play-icon-512.png')"
```

## Store settings

| Field | Value |
| --- | --- |
| App category | Productivity |
| Tags | Pick up to five from Play's list, such as Productivity, Personal assistant, Notes |
| Email address | A support address. Play shows it on the store page |
| Website | https://mistermorph.com |
| Phone number (optional) | Leave it empty unless you want calls |
| Privacy policy | None yet ([Android Release](android_release.md), Part 1, item 4) |

## App access

Choose **All or some functionality in my app is restricted**, and add one set of instructions:

| Field | Value |
| --- | --- |
| Name | Demo server |
| Username | The demo server's https address |
| Password | Its Console password |
| Any other information | Morph is a client for a self-hosted Mister Morph server. On the first screen, enter the address above as the server, then the password. The demo server is provided for review and has a model configured, so chat answers. |

Keep the demo server running while a review is pending, as for App Review ([iOS Release](ios_release.md), Part 10).

## Content rating

Fill in the questionnaire with a contact email. Morph is an AI chat client: the agent writes text, and users can send it text, photos and voice. It has no violence, sexual content, gambling or purchases of its own, shares no location, and lets users talk only to their own agent, not to other people. Answer the questions about user interaction and AI-generated content accordingly; the rating comes from the answers.

## Target audience and content

- **Target age**: 18 and over only. The app connects to a server the user runs, and lower ages would bring in the Families policy.
- **Appeal to children**: No.

## Data safety

Answer for what leaves the phone. The app sends what the user enters only to the server they sign in to, which the user runs; you receive none of it. The form still asks about data that leaves the device, so declare it, and let the privacy policy say where it goes.

| Question | Answer |
| --- | --- |
| Does your app collect or share any of the required user data types? | Yes |
| Is all of the user data collected by your app encrypted in transit? | No: users may connect to their own server over plain http on their local network |
| Which of the following methods of account creation does your app support? | None: the app signs in to a server; it creates no accounts |
| Do you provide a way for users to request that their data is deleted? | The data stays on the user's own server, where they delete it themselves; say so in the privacy policy |

The data types to declare, each **collected**, **not shared**, **required** for the feature that sends it, for **App functionality** only:

| Category | Data type | When |
| --- | --- | --- |
| Messages | Other in-app messages | What the user writes to the agent |
| Photos and videos | Photos | Photos the user attaches |
| Audio | Voice or sound recordings | Voice input, sent to the server to be transcribed |
| App activity | Other user-generated content | Todos, scheduled jobs and settings the user changes |

Not collected: location, contacts, device IDs, crash logs, diagnostics. The QR scanner's camera frames stay on the phone; the server address it reads is kept on the phone.

## Release notes

Each release's **Release notes** box takes up to 500 characters per language. Use one line and a link to the release's notes on GitHub, `https://github.com/quailyquaily/mistermorph/releases/tag/<tag>`.

Still missing:

- [ ] **Privacy policy URL**, for the store settings and the Data safety form
- [ ] **Feature graphic**, 1024 × 500
- [ ] **Phone screenshots**, from the internal testing build
- [ ] **Japanese translation** of the store text

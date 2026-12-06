# Using the workspace

In the [homepage preview](/en/#workspace-preview), you can switch Bots, create groups, send sample messages, and browse example files and routines. Open Settings to change the default model. Group and settings changes apply to the current preview session. Install Botora and [configure a model](./getting-started#first-run) to run actual tasks on your device.

## Bots and conversations {#conversations}

1. Choose **New Bot** next to the Bot heading in the sidebar. Give the Bot a name and a role, such as “Check public sources and cite them.”
2. Open the conversation and use the model menu at the top to select a model and its available reasoning options. Each Bot can use a different model.
3. Describe the task, the expected output, and any constraints. Add images or files if needed, then send the message.

Each Bot has its own conversation, file workspace, browser session, and task queue. Ordinary messages queue while the Bot is busy. To interject, use `Ctrl+Enter` (`Command+Enter` also works on macOS) or choose **Send directly** from the send button. Use `Shift+Enter` to insert a line break. On a phone, use the send button.

Open **Token Usage** in the sidebar to review usage by time and task. A Bot’s action menu also has options for pinning, appearance, and archiving.

## Group collaboration {#groups}

Select **New Group** next to Groups in the sidebar, choose 2 to 64 Bots, then enter a group name and select a conversation mode. You can add a topic to describe the shared objective of the group.

| Mode | When to use it |
| --- | --- |
| Free Discussion | Let Bots discuss a question and converge on a conclusion |
| @-Mention Only | Trigger only the Bot you mention, or allow one group member to @-mention another |

For example, have a research Bot collect sources and a writing Bot draft the result. You can pause, continue, or end a discussion. In an individual conversation, Bots can also consult other Bots or delegate tasks to them.

## Browser and desktop takeover {#takeover}

1. Describe the browser or desktop task in a Bot conversation. When you need to step in, open **Workspace → Screen** in the conversation header.
2. Select the active page or desktop and use the takeover control. The Bot pauses its actions while you handle sign-in, form confirmation, or another step that needs judgment.
3. Use **Return to Bot** when you finish. The Bot observes the current screen before continuing. A shared browser session keeps the current page and sign-in state. Enter sensitive information on trusted pages.

Host permissions apply per Bot. Standard control asks for confirmation for desktop input and sensitive operations. Choose the host permissions the task requires. When a confirmation card appears, review the action and its target before approving it.

Desktop takeover needs a usable graphical session on the host. macOS requires Screen Recording and Accessibility permissions. See the [platform requirements in the repository](https://github.com/yuluo688/Botora#5-host-control--desktop-h264-takeover) for desktop video dependencies on Windows and Linux.

## Files and attachments {#files}

- **Bot workspace**. Open **Workspace → Files** in the conversation header to upload and download files or create folders. You can preview UTF-8 text and Markdown, then save edits as a copy.
- **All files**. Use **Files** in the left sidebar to browse files across Bots. For a task with a file deliverable, ask the Bot to save it in its workspace and report the filename.
- **Chat attachments**. Add images or files in the composer so the Bot can use them for the current request. Check the size and count limits displayed by the app.

## Routines and extensions {#automation}

Tell the Bot what to do, when to run, and which time zone to use. For example, ask it to summarize workspace changes every Friday at 5 p.m. Beijing time. Botora supports one-time, interval, daily, and weekly routines. Ask for an in-app reminder when you only need a notification.

Open **Workspace → Manage → Routines** to review, disable, or delete a Bot’s routines. The **Routines** page in the sidebar shows schedules and run history across Bots.

Manage MCP services and Skills in application settings. After adding an MCP service, test its connection and fetch its tools, then select the services and Skills the Bot should use in its extension settings.

See [Deployment and maintenance](./deployment) for remote access, storage locations, and backups.

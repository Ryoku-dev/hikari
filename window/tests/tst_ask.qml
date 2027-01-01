import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// Ryoni sidebar & action-feed integration: toggling the docked sidebar from
// the masthead, loading models, sending prompts, watching live ask.activity
// tool rows and ask.stream frames, applying/undoing/redoing plans inline, and
// handling ask.navigate and fallback AskPlanBar when the sidebar is closed.
TestCase {
    id: testCase
    name: "RyoniAskIntegration"
    when: windowShown
    property string initialPage: "now"
    property string initialLink: ""

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property var modelsResult: ({
            models: [
                { id: "ryoni/pool/auto", harness: "ryoni", provider: "pool", model: "auto", name: "Ryoni Auto", group: "ryoni", tools: true },
                { id: "ryoni/pool/free", harness: "ryoni", provider: "pool", model: "free", name: "Ryoni Free", group: "ryoni", tools: true },
                { id: "pi/anthropic/sonnet", harness: "pi", provider: "anthropic", model: "sonnet", name: "Claude Sonnet", group: "pi", vision: true, tools: true }
            ],
            selected: { id: "ryoni/pool/free", harness: "ryoni", provider: "pool", model: "free", name: "Ryoni Free", group: "ryoni", tools: true }
        })
        property int chatSeq: 0
        property bool holdNextChat: false
        property int heldChatId: -1
        property var heldChatReq: null
        property var chatResult: ({ turn: "turn-1", harness: "ryoni", provider: "pool", model: "free" })
        property var viewResult: ({
            id: "ABCDEF234567",
            state: "planned",
            tool: "hikari_game_settings",
            title: "Update settings for Cyberpunk 2077",
            yes: "Apply settings",
            rows: [{ label: "FSR", from: "off", to: "on" }],
            total: 1,
            note: "Reversible per-game setting.",
            warn: false,
            drawn: true
        })
        property var applyResult: ({ ok: true, said: "Updated settings for Cyberpunk 2077", undo: "ABCDEF234567" })
        property var undoResult: ({ ok: true, said: "Restored settings" })
        property var savedChats: []
        property var savedChat: ({
            id: "CHATBBBBBBBB", title: "Old chat about mods",
            messages: [{ role: "user", content: "Old question" }, { role: "assistant", content: "Old answer" }],
            entries: [{ id: "u-1", kind: "user", text: "Old question" },
                      { id: "a-1", kind: "assistant", text: "Old answer", streaming: false }]
        })
        property var againResult: ({ ok: true, said: "Updated settings for Cyberpunk 2077", undo: "HIJKLM234567", id: "HIJKLM234567" })
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (method === "daemon.status") {
                response(id, JSON.stringify({version: "0.10.5", commit: "", uptime_seconds: 12,
                                             socket: "/run/hikari.sock", stores: []}), "")
                return
            }
            if (method === "ask.models") { response(id, JSON.stringify(modelsResult), ""); return }
            if (method === "ask.chat") {
                if (holdNextChat && heldChatId === -1) {
                    heldChatId = id
                    heldChatReq = JSON.parse(params)
                    holdNextChat = false
                    return
                }
                chatSeq++
                const req = JSON.parse(params)
                const cid = req.chat_id || ("CHATA" + String(chatSeq).padStart(7, "A"))
                if (!savedChats.some(c => c.id === cid)) {
                    savedChats = [{ id: cid, title: req.title || "Chat", updated: chatSeq, count: 1, preview: "" }].concat(savedChats)
                }
                response(id, JSON.stringify({ turn: "turn-" + chatSeq, chat_id: cid, harness: "ryoni", provider: "pool", model: "free" }), "")
                return
            }
            if (method === "ask.chats.active") { response(id, JSON.stringify({ turns: [] }), ""); return }
            if (method === "ask.view") { response(id, JSON.stringify(viewResult), ""); return }
            if (method === "ask.apply") { response(id, JSON.stringify(applyResult), ""); return }
            if (method === "ask.undo") { response(id, JSON.stringify(undoResult), ""); return }
            if (method === "ask.again") { response(id, JSON.stringify(againResult), ""); return }
            if (method === "ask.chats.list") { response(id, JSON.stringify({ chats: savedChats }), ""); return }
            if (method === "ask.chats.get") { response(id, JSON.stringify(savedChat), ""); return }
            if (method === "ask.chats.save") {
                const rec = JSON.parse(params)
                rec.id = rec.id || "CHATAAAAAAAA"
                rec.title = rec.title || "Saved"
                response(id, JSON.stringify(rec), "")
                return
            }
            if (method === "ask.chats.delete") { response(id, JSON.stringify({ deleted: true }), ""); return }
            response(id, "{}", "")
        }
        function copy(text) {}
        function localPath(url) { return String(url).replace("file://", "") }
    }
    Component { id: app; Frame.Main { width: 1200; height: 760 } }

    function init() {
        Frame.Hikari.bridge = nativeBridge
        Frame.Hikari.pending.clear()
        Frame.Hikari.serial = 0
        Frame.Hikari.generation = 0
        Frame.Hikari.daemonState = "offline"
        Frame.Hikari.daemonError = ""
        Frame.Hikari.status = null
        Frame.Hikari.version = ""
        Frame.Hikari.updateInfo = null
        Frame.Hikari.modsJob = null
        Lib.LibraryData.games = []
        Lib.LibraryData.installs = {}
        Lib.LibraryData.running = {}
        Lib.LibraryData.loaded = false
        Lib.LibraryData.loading = false
        Lib.LibraryData.refreshing = false
        Lib.LibraryData.error = ""
        Lib.LibraryData.covers = ({})
        Lib.LibraryData.coverPending = ({})
        Lib.LibraryData.coverQueue = []
        Lib.LibraryData.coverQueued = ({})
        Lib.LibraryData.coverFlushScheduled = false
        nativeBridge.calls = []
        nativeBridge.savedChats = []
        nativeBridge.chatSeq = 0
        nativeBridge.holdNextChat = false
        nativeBridge.heldChatId = -1
        nativeBridge.heldChatReq = null
        Lithic.reduceMotion = true
        Lithic.undo = null
    }

    function callsTo(method) {
        return nativeBridge.calls.filter(c => c[0] === method).map(c => JSON.parse(c[1]))
    }

    function test_sidebarTogglesStreamsActionsAndAppliesPlan() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        verify(win.windowToken.length === 12)
        const btn = findChild(win.contentItem, "askButton")
        const sidebar = findChild(win.contentItem, "ryoniSidebar")
        verify(btn)
        verify(sidebar)
        compare(win.ryoniOpen, false)
        compare(sidebar.visible, false)

        // Navigate to a game page and sync context.
        win.navigate("game/epic/cyberpunk")
        win.detailTitle = "Cyberpunk 2077"
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({ state: "live" }))
        tryVerify(() => callsTo("ask.context.set").length >= 1)
        const ctx = callsTo("ask.context.set").pop()
        compare(ctx.data.game, "epic/cyberpunk")
        compare(ctx.data.game_name, "Cyberpunk 2077")

        // Clicking Ryoni button opens the docked sidebar and loads models.
        btn.clicked()
        compare(win.ryoniOpen, true)
        compare(win.ryoniDocked, true)
        compare(sidebar.visible, true)
        tryVerify(() => callsTo("ask.models").length === 1)
        compare(sidebar.contextLabel, "Cyberpunk 2077")

        // Sending a prompt calls ask.chat with context and selected model.
        sidebar.sendPrompt("Why won't this game launch?")
        tryVerify(() => callsTo("ask.chat").length === 1)
        const req = callsTo("ask.chat")[0]
        compare(req.messages[0].content, "Why won't this game launch?")
        compare(req.context.data.game, "epic/cyberpunk")
        compare(req.model, "free")
        compare(sidebar.busy, true)

        // Live ask.activity tool events appear in the action feed.
        nativeBridge.daemonEvent("ask.activity", JSON.stringify({
            id: "act-1", turn: "turn-1", phase: "start", tool: "hikari_diagnose", title: "Diagnosing game for Cyberpunk 2077"
        }))
        nativeBridge.daemonEvent("ask.activity", JSON.stringify({
            id: "act-1", turn: "turn-1", phase: "done", tool: "hikari_diagnose", title: "Diagnosing game for Cyberpunk 2077",
            ok: true, detail: "Detected issues: prefix missing"
        }))
        tryVerify(() => sidebar.entries.some(e => e.kind === "action" && e.status === "done" && e.ok === true))

        // Streaming text + plan + done frames arrive.
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-1", from: "Ryoni Free" }))
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-1", delta: "Found a fix." }))
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-1", plan: nativeBridge.viewResult }))
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-1", done: true }))
        compare(sidebar.busy, false)

        // Inline plan card lets the user Apply -> Undo -> Redo right in the sidebar.
        const applyBtn = findChild(sidebar, "ryoniPlanApply")
        verify(applyBtn)
        applyBtn.clicked()
        tryVerify(() => callsTo("ask.apply").length === 1)
        compare(callsTo("ask.apply")[0].id, "ABCDEF234567")

        const undoBtn = findChild(sidebar, "ryoniPlanUndo")
        verify(undoBtn)
        tryCompare(undoBtn, "visible", true)
        undoBtn.clicked()
        tryVerify(() => callsTo("ask.undo").length === 1)

        const redoBtn = findChild(sidebar, "ryoniPlanRedo")
        verify(redoBtn)
        tryCompare(redoBtn, "visible", true)
        redoBtn.clicked()
        tryVerify(() => callsTo("ask.again").length === 1)

        // Closing via header close button hides the sidebar.
        const closeBtn = findChild(sidebar, "ryoniClose")
        verify(closeBtn)
        closeBtn.clicked()
        compare(win.ryoniOpen, false)
        win.close()
    }

    function test_sidebarResizeAndReset() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        const btn = findChild(win.contentItem, "askButton")
        const sidebar = findChild(win.contentItem, "ryoniSidebar")
        const resizer = findChild(win.contentItem, "ryoniResizer")
        verify(btn && sidebar && resizer)
        compare(resizer.visible, false)

        btn.clicked()
        tryCompare(resizer, "visible", true)
        const initialW = win.ryoniWidth
        verify(initialW >= 320 && initialW <= 760)

        // Programmatic resize clamps within [minWidth, maxWidth].
        win.setRyoniWidth(9999)
        compare(win.ryoniWidth, win.ryoniMaxWidth)
        win.setRyoniWidth(120)
        compare(win.ryoniWidth, win.ryoniMinWidth)

        // Real pointer drag widens the sidebar smoothly.
        win.setRyoniWidth(360)
        wait(20)
        const rx = resizer.x + resizer.width / 2
        const ry = resizer.y + resizer.height / 2
        mousePress(win.contentItem, rx, ry)
        mouseMove(win.contentItem, rx - 140, ry)
        mouseRelease(win.contentItem, rx - 140, ry)
        verify(win.ryoniWidth > 450)

        // Double-click resets back to default responsive width.
        mouseDoubleClickSequence(win.contentItem, resizer.x + resizer.width / 2, resizer.y + resizer.height / 2)
        compare(win.ryoniCustomWidth, 0)
        compare(win.ryoniWidth, initialW)

        win.close()
    }

    function test_chatHistoryRestoresSavesAndSwitches() {
        nativeBridge.savedChats = [{ id: "CHATBBBBBBBB", title: "Old chat about mods", updated: 1, count: 2, preview: "Old answer" }]
        const win = createTemporaryObject(app, testCase)
        verify(win)
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({ state: "live" }))
        const btn = findChild(win.contentItem, "askButton")
        const sidebar = findChild(win.contentItem, "ryoniSidebar")
        btn.clicked()
        // The latest saved conversation is restored on first open.
        tryVerify(() => callsTo("ask.chats.list").length >= 1)
        tryCompare(sidebar, "chatId", "CHATBBBBBBBB")
        compare(sidebar.history.length, 2)
        compare(sidebar.entries.length, 2)

        // A new chat clears the feed; sending persists it via ask.chat assigning chat_id.
        findChild(sidebar, "ryoniClear").clicked()
        compare(sidebar.chatId, "")
        compare(sidebar.entries.length, 0)
        sidebar.sendPrompt("Check prefixes")
        tryVerify(() => callsTo("ask.chat").length >= 1)
        tryVerify(() => sidebar.chatId !== "")
        const firstChatId = sidebar.chatId
        const firstTurn = sidebar.activeTurn

        // Starting a new chat while the first turn is still running MUST NOT cancel it!
        findChild(sidebar, "ryoniClear").clicked()
        compare(callsTo("ask.cancel").length, 0)
        compare(sidebar.chatId, "")
        compare(sidebar.busy, false)
        compare(sidebar.bgRunningCount, 1)

        // User can immediately start a second concurrent chat.
        sidebar.sendPrompt("Second parallel question")
        tryVerify(() => callsTo("ask.chat").length >= 2)
        tryVerify(() => sidebar.chatId !== "" && sidebar.chatId !== firstChatId)

        // When the first background turn finishes, it marks that chat unread without disturbing the second.
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: firstTurn, chat_id: firstChatId, done: true }))
        compare(sidebar.bgRunningCount, 0)
        verify(!!sidebar.unreadChats[firstChatId])
        compare(sidebar.busy, true)

        // Opening the history view and switching back clears unread state.
        const toggle = findChild(sidebar, "ryoniHistoryToggle")
        toggle.clicked()
        compare(sidebar.historyOpen, true)
        sidebar.openChat("CHATBBBBBBBB")
        tryCompare(sidebar, "chatId", "CHATBBBBBBBB")
        compare(sidebar.historyOpen, false)
        win.close()
    }

    function test_modelPickerGroupsFilterAndPick() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({ state: "live" }))
        findChild(win.contentItem, "askButton").clicked()
        const sidebar = findChild(win.contentItem, "ryoniSidebar")
        tryVerify(() => sidebar.modelsLoaded)
        verify(sidebar.modelGroups.length >= 2)

        // Test spatial unfold animation with motion enabled as well as reduced.
        Lithic.reduceMotion = false
        findChild(sidebar, "ryoniModelsToggle").clicked()
        compare(sidebar.modelsOpen, true)
        const unfold = findChild(sidebar, "ryoniModelsUnfold")
        verify(unfold)
        tryVerify(() => unfold.r > 0.99, 1500)

        sidebar.pickModelById("pi/anthropic/sonnet")
        compare(sidebar.modelsOpen, false)
        tryVerify(() => unfold.r < 0.01, 1500)
        compare(sidebar.modelLabel, "Claude Sonnet")
        compare(sidebar.modelIsOni, false)
        Lithic.reduceMotion = true
        win.close()
    }

    function test_progressBannerAndAutoAppliedReceipt() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({ state: "live" }))
        findChild(win.contentItem, "askButton").clicked()
        const sidebar = findChild(win.contentItem, "ryoniSidebar")
        const banner = findChild(sidebar, "ryoniProgressBanner")
        verify(banner)
        compare(banner.active, false)

        sidebar.sendPrompt("Fix and launch Cyberpunk")
        tryVerify(() => callsTo("ask.chat").length === 1)
        compare(banner.active, true)

        nativeBridge.daemonEvent("ask.activity", JSON.stringify({
            id: "act-web", turn: "turn-1", phase: "start", tool: "web_search", title: "Searching ProtonDB"
        }))
        tryCompare(banner, "stepCount", 1)
        compare(banner.statusText, "Searching ProtonDB")

        nativeBridge.daemonEvent("ask.activity", JSON.stringify({
            id: "act-web", turn: "turn-1", phase: "done", tool: "web_search", title: "Searching ProtonDB", ok: true
        }))

        // Agent-mode apply_now emits a plan already in state "done" with undo receipt.
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({
            turn: "turn-1",
            plan: {
                id: "AUTOAPPLY123",
                state: "done",
                tool: "hikari_game_settings",
                title: "Enabled FSR and GameMode",
                rows: [{ label: "FSR", from: "off", to: "on" }],
                total: 1,
                undo: "AUTOAPPLY123",
                said: "Enabled FSR and GameMode"
            }
        }))
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-1", done: true }))
        compare(banner.active, false)

        const undoBtn = findChild(sidebar, "ryoniPlanUndo")
        verify(undoBtn)
        tryCompare(undoBtn, "visible", true)
        undoBtn.clicked()
        tryVerify(() => callsTo("ask.undo").length === 1)
        compare(callsTo("ask.undo")[0].id, "AUTOAPPLY123")
        win.close()
    }

    function test_followUpSuggestionsParseAndSend() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({ state: "live" }))
        win.navigate("game/epic/cyberpunk")
        win.detailTitle = "Cyberpunk 2077"
        findChild(win.contentItem, "askButton").clicked()
        const sidebar = findChild(win.contentItem, "ryoniSidebar")

        sidebar.sendPrompt("Fix Cyberpunk launch crash")
        tryVerify(() => callsTo("ask.chat").length === 1)
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({
            turn: "turn-1",
            from: "Ryoni Auto",
            delta: "Fixed Cyberpunk.\n\n<suggestions>\n- Optimize settings for my hardware\n- Enable MangoHud to check FPS\n</suggestions>"
        }))
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-1", done: true }))

        const sugBlock = findChild(sidebar, "ryoniSuggestions")
        verify(sugBlock)
        compare(sugBlock.visible, true)
        compare(sidebar.followUpSuggestions.length, 2)
        compare(sidebar.followUpSuggestions[0], "Optimize settings for my hardware")

        // Raw <suggestions> tags must be stripped from persisted assistant text.
        const lastAssistant = sidebar.entries.find(e => e.kind === "assistant")
        verify(lastAssistant)
        compare(lastAssistant.text, "Fixed Cyberpunk.")

        // Clicking a suggestion chip clears suggestions and immediately starts the next turn.
        const chip = findChild(sugBlock, "ryoniSuggestionChip")
        verify(chip)
        tryVerify(() => chip.width > 40 && chip.height > 20)
        wait(20)
        mouseClick(chip)
        tryVerify(() => callsTo("ask.chat").length === 2)
        const req2 = callsTo("ask.chat")[1]
        compare(req2.messages[req2.messages.length - 1].content, "Optimize settings for my hardware")
        compare(sidebar.followUpSuggestions.length, 0)
        win.close()
    }

    function test_fallbackPlanBarWhenSidebarClosedAndNavigate() {
        const win = createTemporaryObject(app, testCase)
        verify(win)

        // With sidebar closed, an external ask.job planned event shows AskPlanBar.
        nativeBridge.daemonEvent("ask.job", JSON.stringify({ job: "ABCDEF234567", state: "planned", window: win.windowToken }))
        const bar = findChild(win.contentItem, "askPlanBar")
        verify(bar)
        tryCompare(bar, "visible", true)

        const dismissBtn = findChild(bar, "askPlanDismiss")
        verify(dismissBtn)
        dismissBtn.clicked()
        tryVerify(() => callsTo("ask.drop").length === 1)
        tryCompare(bar, "visible", false)

        // ask.navigate jumps directly to the requested target.
        nativeBridge.daemonEvent("ask.navigate", JSON.stringify({ target: "mods/cyberpunk2077" }))
        tryCompare(win, "routeKey", "mods")
        compare(win.subpage, "cyberpunk2077")
        win.close()
    }

    function test_regenerateCancelIdempotencyAndRedoIdUpdate() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({ state: "live" }))
        findChild(win.contentItem, "askButton").clicked()
        const sidebar = findChild(win.contentItem, "ryoniSidebar")

        // 1. Send a turn with tool + plan + assistant, then regenerateLast().
        sidebar.sendPrompt("Optimize my game")
        tryVerify(() => callsTo("ask.chat").length === 1)
        nativeBridge.daemonEvent("ask.activity", JSON.stringify({
            id: "act-opt", turn: "turn-1", phase: "start", tool: "hikari_diagnose", title: "Diagnosing"
        }))
        nativeBridge.daemonEvent("ask.activity", JSON.stringify({
            id: "act-opt", turn: "turn-1", phase: "done", tool: "hikari_diagnose", title: "Diagnosing", ok: true
        }))
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({
            turn: "turn-1", delta: "First answer.", plan: nativeBridge.viewResult
        }))
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-1", done: true }))
        compare(sidebar.busy, false)

        // Undo -> Redo -> Undo must propagate the new plan ID ("HIJKLM234567") from ask.again!
        const applyBtn = findChild(sidebar, "ryoniPlanApply")
        verify(applyBtn)
        applyBtn.clicked()
        tryVerify(() => callsTo("ask.apply").length === 1)
        const undoBtn = findChild(sidebar, "ryoniPlanUndo")
        tryCompare(undoBtn, "visible", true)
        undoBtn.clicked()
        tryVerify(() => callsTo("ask.undo").length === 1)
        const redoBtn = findChild(sidebar, "ryoniPlanRedo")
        tryCompare(redoBtn, "visible", true)
        redoBtn.clicked()
        tryVerify(() => callsTo("ask.again").length === 1)
        tryCompare(undoBtn, "visible", true)
        undoBtn.clicked()
        tryVerify(() => callsTo("ask.undo").length === 2)
        compare(callsTo("ask.undo")[1].id, "HIJKLM234567")

        // Regenerate removes old turn's user bubble + action + plan + assistant without duplicating user bubble.
        sidebar.regenerateLast()
        tryVerify(() => callsTo("ask.chat").length === 2)
        const userEntries = sidebar.entries.filter(e => e.kind === "user")
        compare(userEntries.length, 1)
        compare(userEntries[0].text, "Optimize my game")

        // 2. Cancel mid-stream, then receive late daemon done: history must NOT duplicate assistant entry.
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-2", delta: "Partial text" }))
        sidebar.flushDeltaBuffer()
        sidebar.cancelTurn()
        const histLenAfterCancel = sidebar.history.length
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-2", done: true, canceled: true }))
        compare(sidebar.history.length, histLenAfterCancel)
        win.close()
    }

    function test_chronologicalInterleavingBetweenTextAndTools() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({ state: "live" }))
        findChild(win.contentItem, "askButton").clicked()
        const sidebar = findChild(win.contentItem, "ryoniSidebar")
        verify(sidebar)

        sidebar.sendPrompt("Fix Kikokugai locale")
        tryVerify(() => callsTo("ask.chat").length === 1)

        // Agent says something first...
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-1", delta: "Checking locale first." }))
        sidebar.flushDeltaBuffer()

        // ...then calls a tool (must land BELOW the first message)...
        nativeBridge.daemonEvent("ask.activity", JSON.stringify({
            id: "act-loc-1", turn: "turn-1", phase: "start", tool: "hikari_prefix_plan", title: "Setting game-only locale"
        }))
        nativeBridge.daemonEvent("ask.activity", JSON.stringify({
            id: "act-loc-1", turn: "turn-1", phase: "done", tool: "hikari_prefix_plan", title: "Setting game-only locale", ok: true
        }))

        // ...then sends follow-up reply text (must open a NEW bubble BELOW the tool row).
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-1", delta: "Done. Isolated locale is active." }))
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-1", done: true }))
        compare(sidebar.busy, false)

        compare(sidebar.entries.length, 4)
        compare(sidebar.entries[0].kind, "user")
        compare(sidebar.entries[1].kind, "assistant")
        compare(sidebar.entries[1].text, "Checking locale first.")
        compare(sidebar.entries[2].kind, "action")
        compare(sidebar.entries[3].kind, "assistant")
        compare(sidebar.entries[3].text, "Done. Isolated locale is active.")
        compare(sidebar.history.length, 2)
        compare(sidebar.history[1].role, "assistant")
        compare(sidebar.history[1].content, "Checking locale first.\n\nDone. Isolated locale is active.")

        // Turn 2: text -> tool call -> done with NO trailing text must still save the pre-tool
        // assistant text into history (and strip <suggestions> from sealed bubbles).
        sidebar.sendPrompt("Run final check")
        tryVerify(() => callsTo("ask.chat").length === 2)
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-2", delta: "Running check.\n<suggestions>\n- Check logs\n</suggestions>" }))
        sidebar.flushDeltaBuffer()
        nativeBridge.daemonEvent("ask.activity", JSON.stringify({
            id: "act-end-1", turn: "turn-2", phase: "start", tool: "hikari_diagnose", title: "Diagnosing"
        }))
        nativeBridge.daemonEvent("ask.activity", JSON.stringify({
            id: "act-end-1", turn: "turn-2", phase: "done", tool: "hikari_diagnose", title: "Diagnosing", ok: true
        }))
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({ turn: "turn-2", done: true }))
        compare(sidebar.history.length, 4)
        compare(sidebar.history[3].role, "assistant")
        compare(sidebar.history[3].content, "Running check.")
        const sealedEntry = sidebar.entries.find(e => e.kind === "assistant" && e.turn === "turn-2")
        verify(sealedEntry)
        compare(sealedEntry.text, "Running check.")
        win.close()
    }

    function test_earlyNewChatEventsNotDroppedAndRetryDoesNotDuplicate() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({ state: "live" }))
        findChild(win.contentItem, "askButton").clicked()
        const sidebar = findChild(win.contentItem, "ryoniSidebar")
        verify(sidebar)

        // Hold ask.chat reply to simulate early activity/stream arriving first on a brand-new chat.
        nativeBridge.holdNextChat = true

        sidebar.sendPrompt("First prompt on fresh chat")
        tryVerify(() => nativeBridge.heldChatId >= 0)
        const heldChatId = nativeBridge.heldChatId
        const heldChatReq = nativeBridge.heldChatReq
        verify(heldChatReq.chat_id && heldChatReq.chat_id.length === 12, "client must supply valid 12-char chat_id")

        // Emit activity + delta BEFORE ask.chat reply returns.
        nativeBridge.daemonEvent("ask.activity", JSON.stringify({
            id: "act-early", turn: "turn-early", chat_id: heldChatReq.chat_id,
            phase: "start", tool: "hikari_inspect", title: "Early inspect"
        }))
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({
            turn: "turn-early", chat_id: heldChatReq.chat_id, delta: "Early delta!"
        }))
        sidebar.flushDeltaBuffer()
        verify(sidebar.entries.some(e => e.kind === "action" && e.actId === "act-early"),
            "early ask.activity was dropped")
        verify(sidebar.entries.some(e => e.kind === "assistant" && e.text === "Early delta!"),
            "early ask.stream delta was dropped")

        // Finish with an error so Retry button appears.
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({
            turn: "turn-early", chat_id: heldChatReq.chat_id, error: "Temporary failure", done: true
        }))
        nativeBridge.response(heldChatId, JSON.stringify({
            turn: "turn-early", chat_id: heldChatReq.chat_id, harness: "ryoni", provider: "pool", model: "free"
        }), "")

        // Wait for error Retry button, click it, and verify user bubble is NOT duplicated.
        const retryBtn = findChild(sidebar, "ryoniErrorRetry") || (function() {
            let found = null
            function walk(item) {
                if (found || !item) return
                if (item.text === "Retry" && typeof item.clicked === "function") { found = item; return }
                for (const c of item.children || []) walk(c)
            }
            walk(sidebar)
            return found
        })()
        verify(retryBtn, "error Retry button should be visible")
        retryBtn.clicked()
        tryVerify(() => callsTo("ask.chat").length === 2)
        compare(sidebar.entries.filter(e => e.kind === "user").length, 1,
            "Retry must regenerate instead of duplicating the user bubble")

        // Failed ask.again must keep plan state 'back' so Redo remains available.
        const prevAgain = nativeBridge.againResult
        nativeBridge.againResult = { ok: false, said: "Redo failed temporarily" }
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({
            turn: "turn-1", chat_id: sidebar.chatId, plan: nativeBridge.viewResult
        }))
        nativeBridge.daemonEvent("ask.stream", JSON.stringify({
            turn: "turn-1", chat_id: sidebar.chatId, done: true
        }))
        findChild(sidebar, "ryoniPlanApply").clicked()
        tryVerify(() => callsTo("ask.apply").length === 1)
        findChild(sidebar, "ryoniPlanUndo").clicked()
        tryVerify(() => callsTo("ask.undo").length === 1)
        const redoBtn = findChild(sidebar, "ryoniPlanRedo")
        tryCompare(redoBtn, "visible", true)
        redoBtn.clicked()
        tryVerify(() => callsTo("ask.again").length === 1)
        const planEntry = sidebar.entries.find(e => e.kind === "plan")
        compare(planEntry.plan.state, "back", "failed ask.again must keep card in 'back' state")
        compare(planEntry.said, "Redo failed temporarily")
        verify(redoBtn.visible, "Redo button must stay visible after failed ask.again")
        nativeBridge.againResult = prevAgain
        win.close()
    }
}

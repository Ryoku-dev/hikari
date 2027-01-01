import QtQuick
import QtQuick.Layouts
import Lithic
import "ask"
import "ask/models.js" as Models

// Docked Ryoni companion sidebar built on Ryoku's style tokens.
CutRect {
    id: root

    property bool open: false
    property bool overlay: false
    property string contextLabel: ""
    property string contextGame: ""
    property bool onGamePage: false

    // Active conversation identity & persistence state.
    property string chatId: ""
    property string chatTitle: ""
    property var chats: []
    property string historyQuery: ""
    property bool historyOpen: false
    property bool historyLoaded: false
    property var unreadChats: ({})

    // Concurrent background turns reported by daemon ({ [turnId]: chatId }).
    property var activeTurns: ({})
    property string pendingStartTurn: ""
    property string pendingChatId: ""
    property int _openGen: 0
    property var _canceledPending: ({})
    property var _deletedChats: ({})
    property var _finalizedTurns: ({})

    onHistoryQueryChanged: {
        if (histSearch && histSearch.text !== historyQuery) histSearch.text = historyQuery
    }

    readonly property string activeTurn: {
        if (pendingStartTurn !== "") return pendingStartTurn
        if (chatId === "") return ""
        for (const tid in activeTurns) {
            if (activeTurns[tid] === chatId) return tid
        }
        return ""
    }
    readonly property bool busy: activeTurn !== ""
    readonly property int bgRunningCount: {
        let n = 0
        for (const tid in activeTurns) {
            if (!root.chatId || activeTurns[tid] !== root.chatId) n++
        }
        return n
    }
    readonly property int unreadCount: Object.keys(unreadChats).length
    property string lastUserPrompt: ""

    // Available models from `ask.models` and current selection.
    property var models: []
    property var selectedModel: null
    property bool modelsOpen: false
    property bool modelsLoaded: false
    property bool modelsLoading: false

    // Conversation messages sent to `ask.chat` ({role, content}).
    property var history: []
    // entries drives entriesModel incrementally so streaming tokens don't rebuild delegates
    property var entries: []
    property int seq: 0
    property int telemetryTick: 0
    property var expandedActions: ({})
    property var expandedPlans: ({})
    property var followUpSuggestions: []
    property var _deltaQueue: ({})
    property bool stickToBottom: true

    ListModel { id: entriesModel }

    Timer {
        id: deltaFlushTimer
        interval: 35
        onTriggered: root.flushDeltaBuffer()
    }

    Timer {
        id: refreshTimer
        interval: 1400
        onTriggered: hikari.refresh()
    }

    signal closeRequested()

    readonly property bool engraved: hikari.tone.engraved
    readonly property string selectedModelId: {
        if (!selectedModel) return ""
        if (selectedModel.id) return String(selectedModel.id)
        if (selectedModel.harness && selectedModel.provider && selectedModel.model)
            return selectedModel.harness + "/" + selectedModel.provider + "/" + selectedModel.model
        return ""
    }
    readonly property string modelLabel: selectedModel
        ? (selectedModel.name || selectedModel.model || Lithic.tr("Ryoni"))
        : Lithic.tr("Default model")
    readonly property bool modelIsOni: !selectedModel
        || selectedModel.group === "ryoni"
        || (!selectedModel.group && selectedModel.harness === "ryoni" && selectedModel.provider === "pool")
    readonly property var modelGroups: {
        const list = (models || []).map(m => Object.assign({}, m, {
            id: m.id || (m.harness + "/" + m.provider + "/" + m.model),
            group: m.group || m.harness || "ryoni",
            vision: m.vision === true,
            tools: m.tools !== false,
            local: m.local === true
        }))
        return Models.groups(list, selectedModelId, s => Lithic.tr(s))
    }
    readonly property var filteredChats: {
        const q = historyQuery.trim().toLowerCase()
        if (!q) return chats
        return (chats || []).filter(c => {
            const hay = ((c.title || "") + " " + (c.preview || "") + " " + (c.context_label || "")).toLowerCase()
            return hay.indexOf(q) >= 0
        })
    }
    readonly property bool showJumpBottom: !stickToBottom && !historyOpen && feed.contentHeight > feed.height + 40

    // Live progress telemetry for the currently active turn.
    readonly property var turnSteps: {
        const _t = telemetryTick
        if (!root.busy) return []
        const out = []
        for (let i = 0; i < entries.length; ++i) {
            const e = entries[i]
            if (e.kind === "action" && (!e.turn || e.turn === root.activeTurn)) {
                out.push({
                    running: e.status === "running",
                    ok: e.ok !== false,
                    title: e.title || e.tool || "",
                    tool: e.tool || ""
                })
            }
        }
        return out
    }
    readonly property bool turnHasStreamText: {
        const _t = telemetryTick
        if (!root.busy) return false
        for (let i = entries.length - 1; i >= 0; --i) {
            const e = entries[i]
            if (e.kind === "assistant" && (e.turn === root.activeTurn || e.streaming)) {
                return (e.text || "").trim().length > 0
            }
        }
        return false
    }
    readonly property string activeToolName: {
        for (let i = turnSteps.length - 1; i >= 0; --i) {
            if (turnSteps[i].running) return turnSteps[i].tool || ""
        }
        return ""
    }
    readonly property string liveStatusText: {
        for (let i = turnSteps.length - 1; i >= 0; --i) {
            if (turnSteps[i].running) return turnSteps[i].title || Lithic.tr("Working")
        }
        if (turnHasStreamText) return Lithic.tr("Writing reply")
        if (turnSteps.length > 0) return Lithic.tr("Analyzing results")
        return Lithic.tr("Thinking")
    }
    readonly property string lastAssistantId: {
        const _t = telemetryTick
        for (let i = entries.length - 1; i >= 0; --i) {
            if (entries[i].kind === "assistant") return String(entries[i].id || "")
        }
        return ""
    }

    part: overlay ? "drawer" : "nav"
    fill: overlay ? Lithic.stone4 : hikari.tone.side
    strokeWidth: overlay ? 1 : 0
    strokeColor: overlay ? hikari.tone.paneStroke : "transparent"
    shadow: overlay ? "dialog" : ""

    readonly property var quickPrompts: root.onGamePage ? [
        { glyph: "troubleshoot", text: Lithic.tr("Fix this game and verify it launches"), hint: Lithic.tr("Diagnose, repair, test launch") },
        { glyph: "extension", text: Lithic.tr("Check mod health and loaders"), hint: Lithic.tr("DLL overrides, logs, conflicts") },
        { glyph: "speed", text: Lithic.tr("Optimize settings and graphics"), hint: Lithic.tr("FSR, Wayland, HDR, OptiScaler") },
        { glyph: "build", text: Lithic.tr("Check Wine prefix & dependencies"), hint: Lithic.tr("PE DLLs, winetricks, DXVK") }
    ] : [
        { glyph: "inventory_2", text: Lithic.tr("Inspect my library and engines"), hint: Lithic.tr("Games, Proton builds, stores") },
        { glyph: "folder_open", text: Lithic.tr("Check all Wine prefixes"), hint: Lithic.tr("Spot missing or broken prefixes") },
        { glyph: "extension", text: Lithic.tr("List moddable games"), hint: Lithic.tr("Profiles & deploy status") },
        { glyph: "troubleshoot", text: Lithic.tr("Check Hikari diagnostics"), hint: Lithic.tr("Full system & daemon health") }
    ]

    function toolGlyph(tool) {
        if (!tool) return "bolt"
        if (tool === "web_search") return "public"
        if (tool === "web_read") return "article"
        if (tool === "bash") return "terminal"
        if (tool === "edit" || tool === "write") return "edit_document"
        if (tool === "read") return "description"
        if (tool === "ls") return "folder_open"
        if (tool.indexOf("diagnose") >= 0) return "bug_report"
        if (tool.indexOf("mods") >= 0) return "extension"
        if (tool.indexOf("prefix") >= 0) return "build"
        if (tool.indexOf("settings") >= 0) return "tune"
        if (tool.indexOf("game_action") >= 0) return "play_arrow"
        return "search"
    }

    function toolTint(tool) {
        if (tool === "web_search" || tool === "web_read") return Lithic.lapis
        if (tool === "bash" || tool === "edit" || tool === "write") return Lithic.amber
        if (tool === "hikari_game_action") return Lithic.jade
        return hikari.tone.accent
    }

    function nextId(prefix) {
        return prefix + "-" + (++seq)
    }

    function pad2(n) {
        return n < 10 ? "0" + n : String(n)
    }

    function isChatRunning(id) {
        if (!id) return false
        for (const tid in activeTurns) {
            if (activeTurns[tid] === id) return true
        }
        return false
    }

    function relativeTime(unixSec) {
        if (!unixSec) return ""
        const diff = Math.max(0, Math.floor(Date.now() / 1000) - unixSec)
        if (diff < 60) return Lithic.tr("Just now")
        if (diff < 3600) return Lithic.tr("%1m ago").arg(Math.floor(diff / 60))
        if (diff < 86400) return Lithic.tr("%1h ago").arg(Math.floor(diff / 3600))
        const days = Math.floor(diff / 86400)
        if (days < 14) return days === 1 ? Lithic.tr("1d ago") : Lithic.tr("%1d ago").arg(days)
        if (days < 60) return Lithic.tr("%1w ago").arg(Math.floor(days / 7))
        if (days < 365) return Lithic.tr("%1mo ago").arg(Math.floor(days / 30))
        return Lithic.tr("%1y ago").arg(Math.floor(days / 365))
    }

    function planTone(state, warned) {
        if (state === "failed") return "failed"
        if (state === "done") return "alive"
        if (state === "back" || state === "dismissed") return "idle"
        return warned ? "attention" : "becoming"
    }

    function planStateLabel(state, warned) {
        if (state === "running") return Lithic.tr("Applying")
        if (state === "done") return Lithic.tr("Applied")
        if (state === "back") return Lithic.tr("Undone")
        if (state === "failed") return Lithic.tr("Failed")
        if (state === "dismissed") return Lithic.tr("Dismissed")
        if (state === "halted") return Lithic.tr("Halted")
        return warned ? Lithic.tr("Warning") : Lithic.tr("Plan")
    }

    function mineralColor(tone) {
        if (tone === "failed") return Lithic.jasper
        if (tone === "alive") return Lithic.jade
        if (tone === "attention") return Lithic.amber
        if (tone === "becoming") return Lithic.lapis
        return Lithic.fg3
    }

    function toggleActionExpanded(id) {
        const next = Object.assign({}, expandedActions)
        next[id] = !next[id]
        expandedActions = next
    }

    function stripSuggestionsTag(raw) {
        const s = String(raw || "")
        const idx = s.search(/<suggestions\b/i)
        if (idx >= 0) return s.slice(0, idx).replace(/\s+$/, "")
        // yeah this regex is ugly. hides half-streamed "<sugg" tags until the delta finishes
        const tail = s.match(/<\/?s(?:u(?:g(?:g(?:e(?:s(?:t(?:i(?:o(?:n(?:s)?)?)?)?)?)?)?)?)?)?$/i)
        if (tail) return s.slice(0, s.length - tail[0].length).replace(/\s+$/, "")
        return s
    }

    function extractSuggestions(raw) {
        const s = String(raw || "")
        const m = s.match(/\s*<suggestions>\s*([\s\S]*?)\s*(?:<\/suggestions>\s*$|$)/i)
        if (!m) return { clean: s, items: [] }
        const clean = s.slice(0, m.index).replace(/\s+$/, "")
        const body = m[1] || ""
        const lines = body.split("\n")
        const out = []
        const seen = ({})
        for (let i = 0; i < lines.length; ++i) {
            let line = lines[i].trim()
            if (!line) continue
            line = line.replace(/^(?:[-*•]+|\d+[.)])\s*/, "").trim()
            line = line.replace(/^["'`]+|["'`]+$/g, "").trim()
            if (line.length < 3) continue
            if (line.length > 72) line = line.slice(0, 71) + "…"
            const k = line.toLowerCase()
            if (seen[k]) continue
            seen[k] = true
            out.push(line)
            if (out.length === 3) break
        }
        return { clean: clean, items: out }
    }

    function fallbackSuggestionsForTurn(turn) {
        const used = ({})
        let hasPendingPlan = false
        for (let i = 0; i < entries.length; ++i) {
            const e = entries[i]
            if (e.kind === "plan" && e.plan && e.plan.state === "planned") hasPendingPlan = true
            if (turn && e.turn && e.turn !== turn) continue
            if (e.kind === "action" && e.tool) used[e.tool] = true
            if (e.kind === "plan" && e.plan && e.plan.tool) used[e.plan.tool] = true
        }
        if (hasPendingPlan) return []
        const out = []
        if (root.onGamePage) {
            if (!used["hikari_game_settings"]) out.push(Lithic.tr("Optimize settings for my hardware"))
            if (!used["hikari_game_action"]) out.push(Lithic.tr("Launch and verify it runs cleanly"))
            if (!used["hikari_mods_look"] && !used["hikari_mods_plan"]) out.push(Lithic.tr("Check mod health and loaders"))
            if (out.length < 3) out.push(Lithic.tr("Enable MangoHud to check frametimes"))
        } else {
            if (!used["hikari_inspect"]) out.push(Lithic.tr("Profile my hardware for gaming"))
            out.push(Lithic.tr("Check all Wine prefixes"))
            out.push(Lithic.tr("List moddable games"))
        }
        return out.slice(0, 3)
    }

    function togglePlanExpanded(id) {
        const next = Object.assign({}, expandedPlans)
        next[id] = !next[id]
        expandedPlans = next
    }

    function planSummaryTag(plan) {
        if (!plan || !Array.isArray(plan.rows) || plan.rows.length === 0) return ""
        const total = Math.max(plan.rows.length, Number(plan.total || 0))
        if (total > 1) return Lithic.tr("%1 changes").arg(total)
        const r = plan.rows[0]
        const toVal = String(r.to || "").trim()
        const titleLower = String(plan.title || "").toLowerCase()
        if (!toVal || titleLower.indexOf(toVal.toLowerCase()) >= 0) return ""
        return toVal.length > 26 ? toVal.slice(0, 24) + "…" : toVal
    }

    function scrollToEnd(force) {
        if (force) stickToBottom = true
        if (!force && !stickToBottom) return
        Qt.callLater(() => {
            if (feed.contentHeight > feed.height) {
                feed._autoScrolling = true
                feed.contentY = feed.contentHeight - feed.height
                feed._autoScrolling = false
            }
        })
    }

    function _makeModelRow(entry, prevKind, nextKind, isLast, animate) {
        return {
            entryId: String(entry.id || ""),
            kind: String(entry.kind || ""),
            payloadJson: JSON.stringify(entry),
            streamText: entry.kind === "assistant" ? String(entry.text || "") : "",
            streaming: !!entry.streaming,
            prevIsAction: prevKind === "action",
            nextIsAction: nextKind === "action",
            isLast: !!isLast,
            animate: !!animate
        }
    }

    function _refreshModelNeighbors(idx) {
        const n = entriesModel.count
        for (let i = Math.max(0, idx - 1); i <= Math.min(n - 1, idx + 1); ++i) {
            const prevK = i > 0 ? entriesModel.get(i - 1).kind : ""
            const nextK = i + 1 < n ? entriesModel.get(i + 1).kind : ""
            entriesModel.setProperty(i, "prevIsAction", prevK === "action")
            entriesModel.setProperty(i, "nextIsAction", nextK === "action")
            entriesModel.setProperty(i, "isLast", i === n - 1)
        }
        if (n > 0 && idx < n - 1) {
            entriesModel.setProperty(n - 1, "isLast", true)
        }
    }

    function rebuildEntries(list) {
        _deltaQueue = ({})
        deltaFlushTimer.stop()
        const arr = Array.isArray(list) ? list : []
        entries = arr
        entriesModel.clear()
        for (let i = 0; i < arr.length; ++i) {
            const prevK = i > 0 ? arr[i - 1].kind : ""
            const nextK = i + 1 < arr.length ? arr[i + 1].kind : ""
            entriesModel.append(_makeModelRow(arr[i], prevK, nextK, i === arr.length - 1, false))
        }
        telemetryTick++
    }

    function pushEntry(entry, forceScroll) {
        flushDeltaBuffer()
        const n = entries.length
        const prevK = n > 0 ? entries[n - 1].kind : ""
        entries.push(entry)
        entriesModel.append(_makeModelRow(entry, prevK, "", true, true))
        if (n > 0) {
            entriesModel.setProperty(n - 1, "nextIsAction", entry.kind === "action")
            entriesModel.setProperty(n - 1, "isLast", false)
        }
        telemetryTick++
        scrollToEnd(!!forceScroll)
    }

    function insertEntryAt(idx, entry, forceScroll) {
        flushDeltaBuffer()
        const clamped = Math.max(0, Math.min(idx, entries.length))
        entries.splice(clamped, 0, entry)
        const prevK = clamped > 0 ? entries[clamped - 1].kind : ""
        const nextK = clamped + 1 < entries.length ? entries[clamped + 1].kind : ""
        entriesModel.insert(clamped, _makeModelRow(entry, prevK, nextK, clamped === entries.length - 1, true))
        _refreshModelNeighbors(clamped)
        telemetryTick++
        scrollToEnd(!!forceScroll)
    }

    function patchEntryAt(idx, patch, bumpTelemetry) {
        if (idx < 0 || idx >= entries.length) return
        const updated = Object.assign({}, entries[idx], patch)
        entries[idx] = updated
        if (idx < entriesModel.count) {
            entriesModel.setProperty(idx, "payloadJson", JSON.stringify(updated))
            if (updated.kind === "assistant") {
                entriesModel.setProperty(idx, "streamText", String(updated.text || ""))
                entriesModel.setProperty(idx, "streaming", !!updated.streaming)
            }
        }
        if (bumpTelemetry) telemetryTick++
    }

    function removeEntryAt(idx) {
        if (idx < 0 || idx >= entries.length) return
        entries.splice(idx, 1)
        if (idx < entriesModel.count) entriesModel.remove(idx)
        _refreshModelNeighbors(idx)
        telemetryTick++
    }

    function updateEntry(predicate, patch) {
        let changed = false
        for (let i = 0; i < entries.length; ++i) {
            if (predicate(entries[i])) {
                patchEntryAt(i, patch, false)
                changed = true
            }
        }
        if (changed) {
            telemetryTick++
            scrollToEnd(false)
        }
        return changed
    }

    function appendDeltaBuffered(turn, delta, fromLabel) {
        if (!delta) return
        const key = turn || activeTurn || "_default"
        if (!_deltaQueue[key]) _deltaQueue[key] = { turn: turn, text: "", from: fromLabel || "" }
        _deltaQueue[key].text += delta
        if (fromLabel) _deltaQueue[key].from = fromLabel
        if (!deltaFlushTimer.running) deltaFlushTimer.start()
    }

    function flushDeltaBuffer() {
        deltaFlushTimer.stop()
        const keys = Object.keys(_deltaQueue)
        if (keys.length === 0) return
        const batch = _deltaQueue
        _deltaQueue = ({})
        let anyFirstText = false
        for (let k = 0; k < keys.length; ++k) {
            const item = batch[keys[k]]
            if (!item || !item.text) continue
            const turn = item.turn
            // only append if the last row is still this turn's open bubble, otherwise open a new one below the tool/plan
            const lastIdx = entries.length - 1
            const lastE = lastIdx >= 0 ? entries[lastIdx] : null
            const canAppend = lastE && lastE.kind === "assistant" && lastE.streaming &&
                (lastE.turn === turn || lastE.turn === root.pendingStartTurn || !lastE.turn)
            if (canAppend) {
                const idx = lastIdx
                const hadText = (entries[idx].text || "").trim().length > 0
                if (turn && entries[idx].turn !== turn) entries[idx].turn = turn
                entries[idx].text = (entries[idx].text || "") + item.text
                entries[idx].streaming = true
                if (idx < entriesModel.count) {
                    // patch streamText directly so Qt doesn't rebuild the whole delegate every token
                    entriesModel.setProperty(idx, "streamText", entries[idx].text)
                    entriesModel.setProperty(idx, "streaming", true)
                }
                if (!hadText && entries[idx].text.trim().length > 0) anyFirstText = true
            } else {
                const newE = {
                    id: nextId("a"),
                    kind: "assistant",
                    turn: turn || activeTurn,
                    text: item.text,
                    from: item.from || modelLabel,
                    streaming: true
                }
                const n = entries.length
                const prevK = n > 0 ? entries[n - 1].kind : ""
                entries.push(newE)
                entriesModel.append(_makeModelRow(newE, prevK, "", true, true))
                if (n > 0) {
                    entriesModel.setProperty(n - 1, "nextIsAction", false)
                    entriesModel.setProperty(n - 1, "isLast", false)
                }
                anyFirstText = true
            }
        }
        if (anyFirstText) telemetryTick++
        scrollToEnd(false)
    }

    function setTurnActive(turn, cid) {
        if (!turn) return
        const next = Object.assign({}, activeTurns)
        next[turn] = cid || ""
        activeTurns = next
    }

    function clearTurnActive(turn) {
        if (!turn || !activeTurns[turn]) return
        const next = Object.assign({}, activeTurns)
        delete next[turn]
        activeTurns = next
    }

    function handleActiveTurnsEvent(data) {
        if (!data || !Array.isArray(data.turns)) return
        const next = ({})
        for (let i = 0; i < data.turns.length; ++i) {
            const t = data.turns[i]
            if (t && t.turn) next[t.turn] = t.chat_id || ""
        }
        activeTurns = next
    }

    // ── Daemon-backed chat history (safe with concurrent background turns) ──

    function loadChats(restoreLatest) {
        if (Hikari.daemonState !== "live") return
        Hikari.call("ask.chats.list", {}, res => {
            historyLoaded = true
            const list = res && Array.isArray(res.chats) ? res.chats : []
            chats = list
            // Prune stale unread markers for chats that no longer exist.
            const liveIds = ({})
            for (let i = 0; i < list.length; ++i) {
                if (list[i] && list[i].id) liveIds[list[i].id] = true
            }
            const curUnread = Object.keys(unreadChats)
            let pruned = false
            const nextUnread = ({})
            for (let i = 0; i < curUnread.length; ++i) {
                if (liveIds[curUnread[i]]) nextUnread[curUnread[i]] = true
                else pruned = true
            }
            if (pruned) unreadChats = nextUnread
            if (res && Array.isArray(res.active)) handleActiveTurnsEvent({ turns: res.active })
            if (restoreLatest && list.length > 0 && entries.length === 0 && !busy && !pendingStartTurn) {
                openChat(list[0].id)
            }
        }, () => { historyLoaded = true })
    }

    function openChat(id) {
        if (!id) return
        const gen = ++_openGen
        pendingStartTurn = ""
        pendingChatId = ""
        saveTimer.stop()
        refreshTimer.stop()
        Hikari.call("ask.chats.get", { id: id }, rec => {
            if (gen !== _openGen) return
            if (!rec || !rec.id) return
            const running = isChatRunning(rec.id)
            chatId = rec.id
            chatTitle = rec.title || ""
            history = Array.isArray(rec.messages) ? rec.messages : []
            const rawEntries = Array.isArray(rec.entries) ? rec.entries : []
            const cleaned = rawEntries.map(e => {
                if (e.kind === "assistant") {
                    const parsed = extractSuggestions(e.text || "")
                    const sugs = Array.isArray(e.suggestions) && e.suggestions.length > 0 ? e.suggestions : parsed.items
                    return Object.assign({}, e, {
                        text: parsed.clean,
                        suggestions: sugs,
                        streaming: running ? !!e.streaming : false
                    })
                }
                return (!running && e.streaming) ? Object.assign({}, e, { streaming: false }) : e
            })
            rebuildEntries(cleaned)
            followUpSuggestions = []
            if (!running) {
                for (let i = cleaned.length - 1; i >= 0; --i) {
                    if (cleaned[i].kind === "assistant" && Array.isArray(cleaned[i].suggestions) && cleaned[i].suggestions.length > 0) {
                        followUpSuggestions = cleaned[i].suggestions.slice(0, 3)
                        break
                    }
                }
            }
            let maxSeq = cleaned.length
            for (let i = 0; i < cleaned.length; ++i) {
                const m = String(cleaned[i].id || "").match(/(\d+)$/)
                if (m) maxSeq = Math.max(maxSeq, Number(m[1]))
            }
            seq = Math.max(seq, maxSeq + 1)
            expandedActions = ({})
            expandedPlans = ({})
            historyOpen = false
            modelsOpen = false
            stickToBottom = true
            if (unreadChats[id]) {
                const nextUnread = Object.assign({}, unreadChats)
                delete nextUnread[id]
                unreadChats = nextUnread
            }
            lastUserPrompt = ""
            for (let i = history.length - 1; i >= 0; --i) {
                if (history[i].role === "user") {
                    lastUserPrompt = history[i].content || ""
                    break
                }
            }
            scrollToEnd(true)
            Qt.callLater(focusInput)
        }, err => {
            if (gen === _openGen) hikari.notify(err, "", null, { tone: "attention" })
        })
    }

    function saveChat() {
        if (Hikari.daemonState !== "live" || entries.length === 0) return
        if (busy || isChatRunning(chatId)) return
        flushDeltaBuffer()
        const gen = _openGen
        const payload = {
            id: chatId,
            title: chatTitle,
            context_label: contextLabel,
            game: contextGame,
            messages: history,
            entries: entries
        }
        if (selectedModel) payload.model = selectedModel
        Hikari.call("ask.chats.save", payload, rec => {
            if (gen !== _openGen) return
            if (!rec || !rec.id) return
            chatId = rec.id
            if (rec.title) chatTitle = rec.title
            loadChats(false)
        }, () => {})
    }

    function deleteChat(id) {
        if (!id) return
        _deletedChats[id] = true
        Hikari.call("ask.chats.delete", { id: id }, () => {
            chats = chats.filter(c => c.id !== id)
            if (unreadChats[id]) {
                const nextUnread = Object.assign({}, unreadChats)
                delete nextUnread[id]
                unreadChats = nextUnread
            }
            if (chatId === id) {
                startNewChat()
            }
        }, err => hikari.notify(err, "", null, { tone: "attention" }))
    }

    function scheduleSave() {
        saveTimer.restart()
    }

    function loadModels() {
        if (modelsLoaded && models.length > 0) return
        modelsLoading = true
        Hikari.call("ask.models", {}, res => {
            modelsLoading = false
            modelsLoaded = true
            if (res && Array.isArray(res.models)) models = res.models
            if (res && res.selected) selectedModel = res.selected
        }, () => { modelsLoading = false })
    }

    function pickModelById(id) {
        const target = Models.target(id)
        if (!target) return
        const found = (models || []).find(m =>
            m.harness === target.harness && m.provider === target.provider && m.model === target.model)
        if (found) {
            selectedModel = found
        } else {
            selectedModel = Object.assign({ id: id, name: target.model, group: target.harness, tools: true }, target)
        }
        modelsOpen = false
        Qt.callLater(focusInput)
        if (chatId && !busy) scheduleSave()
    }

    function focusInput() {
        if (open && !historyOpen && !modelsOpen) inputField.forceActiveFocus()
    }

    function startNewChat() {
        // Never cancel an active background turn when opening a new chat.
        _openGen++
        saveTimer.stop()
        refreshTimer.stop()
        chatId = ""
        chatTitle = ""
        history = []
        rebuildEntries([])
        expandedActions = ({})
        expandedPlans = ({})
        followUpSuggestions = []
        lastUserPrompt = ""
        pendingStartTurn = ""
        pendingChatId = ""
        historyOpen = false
        modelsOpen = false
        stickToBottom = true
        Qt.callLater(focusInput)
    }

    function editAndResend(prompt) {
        inputField.text = String(prompt || "")
        inputField.cursorPosition = inputField.text.length
        Qt.callLater(focusInput)
    }

    function regenerateLast() {
        if (busy || !lastUserPrompt) return
        const h = history.slice()
        while (h.length > 0 && h[h.length - 1].role === "assistant") {
            h.pop()
        }
        if (h.length === 0 || h[h.length - 1].role !== "user") {
            sendPrompt(lastUserPrompt)
            return
        }
        const prompt = h[h.length - 1].content
        // Remove all entries belonging to the last turn (assistant, actions, plans, shows, errors)
        // AND the matching trailing user bubble so sendPrompt() does not duplicate it.
        const prev = entries.slice()
        while (prev.length > 0 && prev[prev.length - 1].kind !== "user") {
            prev.pop()
        }
        if (prev.length > 0 && prev[prev.length - 1].kind === "user" && prev[prev.length - 1].text === prompt) {
            prev.pop()
        }
        rebuildEntries(prev)
        history = h.slice(0, h.length - 1)
        sendPrompt(prompt)
    }

    function sendPrompt(text) {
        const prompt = String(text || "").trim()
        if (!prompt || busy) return
        modelsOpen = false
        historyOpen = false
        followUpSuggestions = []
        lastUserPrompt = prompt
        if (!chatTitle) chatTitle = prompt.slice(0, 64)
        inputField.text = ""
        stickToBottom = true

        const sentChatId = chatId || hikari.makeWindowToken()
        pushEntry({ id: nextId("u"), kind: "user", text: prompt }, true)
        const nextHistory = history.concat([{ role: "user", content: prompt }])
        history = nextHistory

        const payload = {
            chat_id: sentChatId,
            title: chatTitle,
            context_label: contextLabel,
            messages: nextHistory,
            entries: entries,
            context: hikari.buildAskContext()
        }
        if (selectedModel) {
            payload.harness = selectedModel.harness
            payload.provider = selectedModel.provider
            payload.model = selectedModel.model
            payload.model_name = modelLabel
        }

        const pendingTurn = nextId("turn")
        pendingStartTurn = pendingTurn
        pendingChatId = sentChatId
        pushEntry({
            id: nextId("a"),
            kind: "assistant",
            turn: pendingTurn,
            text: "",
            from: modelLabel,
            streaming: true
        }, true)

        Hikari.call("ask.chat", payload, res => {
            const wasCanceled = !!root._canceledPending[pendingTurn]
            if (wasCanceled) delete root._canceledPending[pendingTurn]
            const stillViewingSame = (root.pendingStartTurn === pendingTurn)
            if (stillViewingSame) {
                root.pendingStartTurn = ""
                root.pendingChatId = ""
            }
            if (!res || !res.turn) {
                if (stillViewingSame) finishStreaming(pendingTurn, wasCanceled)
                return
            }
            const realChatId = res.chat_id || sentChatId
            if (wasCanceled) {
                Hikari.call("ask.cancel", { turn: res.turn, chat_id: realChatId }, () => {}, () => {})
                return
            }
            if (!root._finalizedTurns[String(res.turn)]) {
                setTurnActive(res.turn, realChatId)
            }
            if (stillViewingSame) {
                if (realChatId && root.chatId === "") root.chatId = realChatId
                updateEntry(e => e.kind === "assistant" && e.turn === pendingTurn, { turn: res.turn })
            }
            loadChats(false)
        }, err => {
            delete root._canceledPending[pendingTurn]
            const stillViewingSame = (root.pendingStartTurn === pendingTurn)
            if (stillViewingSame) {
                root.pendingStartTurn = ""
                root.pendingChatId = ""
                finishStreaming(pendingTurn, false)
                pushEntry({ id: nextId("err"), kind: "error", text: err }, true)
            } else {
                hikari.notify(err, "", null, { tone: "attention" })
            }
        })
    }

    function cancelTurn() {
        if (!busy) return
        const turn = activeTurn
        const cid = chatId
        if (pendingStartTurn === turn) {
            _canceledPending[turn] = true
            pendingStartTurn = ""
            pendingChatId = ""
        } else {
            Hikari.call("ask.cancel", { turn: turn, chat_id: cid }, () => {}, () => {})
        }
        clearTurnActive(turn)
        finishStreaming(turn, true)
    }

    function sealStreamingAssistant(turn) {
        flushDeltaBuffer()
        for (let i = entries.length - 1; i >= 0; --i) {
            const e = entries[i]
            if (e.kind === "assistant" && e.streaming && (!turn || e.turn === turn || e.turn === root.pendingStartTurn || !e.turn)) {
                const parsed = extractSuggestions(e.text || "")
                if (!parsed.clean.trim()) {
                    removeEntryAt(i)
                } else {
                    const patch = { text: parsed.clean, streaming: false }
                    if (parsed.items.length > 0) patch.suggestions = parsed.items
                    patchEntryAt(i, patch, true)
                }
            }
        }
    }

    function finishStreaming(turn, canceled, extraSuggestions) {
        flushDeltaBuffer()
        const turnKey = turn ? String(turn) : ""
        let segTexts = []
        let closedAssistant = false
        let parsedSugs = Array.isArray(extraSuggestions) ? extraSuggestions.slice(0, 3) : []
        let markedLastSugs = false
        for (let i = entries.length - 1; i >= 0; --i) {
            const e = entries[i]
            if (e.kind === "assistant" && (e.turn === turn || (e.streaming && (e.turn === pendingStartTurn || !turn)))) {
                if (e.streaming) closedAssistant = true
                const parsed = extractSuggestions(e.text || "")
                if (parsedSugs.length === 0 && parsed.items.length > 0) parsedSugs = parsed.items
                if (parsedSugs.length === 0 && Array.isArray(e.suggestions) && e.suggestions.length > 0) {
                    parsedSugs = e.suggestions.slice(0, 3)
                }
                if (!parsed.clean.trim()) {
                    if (e.streaming) removeEntryAt(i)
                    continue
                }
                segTexts.unshift(parsed.clean)
                if (e.streaming) {
                    patchEntryAt(i, {
                        text: parsed.clean,
                        streaming: false,
                        suggestions: !markedLastSugs ? parsedSugs : []
                    }, false)
                    markedLastSugs = true
                }
                continue
            }
            if (e.kind === "action" && e.status === "running" && (!turn || e.turn === turn)) {
                patchEntryAt(i, { status: "done", ok: !canceled }, false)
            }
        }
        telemetryTick++
        // key by turn so a pre-tool sealed reply still gets saved without doubling up on cancel + late done
        const finalText = segTexts.join("\n\n").trim()
        const alreadyRecorded = turnKey !== "" && !!_finalizedTurns[turnKey]
        if (turnKey !== "") {
            _finalizedTurns[turnKey] = true
        }
        if ((closedAssistant || (!alreadyRecorded && turnKey !== "")) && !alreadyRecorded && finalText !== "") {
            history = history.concat([{ role: "assistant", content: finalText }])
        }
        if (!canceled) {
            const hasPending = entries.some(e => e.kind === "plan" && e.plan && e.plan.state === "planned")
            if (hasPending) {
                followUpSuggestions = []
            } else {
                followUpSuggestions = parsedSugs.length > 0 ? parsedSugs : fallbackSuggestionsForTurn(turn)
            }
        } else {
            followUpSuggestions = []
        }
    }

    function belongsToCurrentChat(data) {
        if (!data) return false
        if (data.chat_id && root.chatId) return data.chat_id === root.chatId
        if (data.chat_id && root.pendingStartTurn !== "" && root.pendingChatId)
            return data.chat_id === root.pendingChatId
        if (data.turn && root.activeTurn) return data.turn === root.activeTurn
        if (root.pendingStartTurn !== "" && data.turn && !data.chat_id) return true
        if (root.pendingStartTurn !== "" && root.chatId === "" && data.chat_id
                && !root._deletedChats[data.chat_id] && !(data.turn && root.activeTurns[data.turn])) {
            return true
        }
        return false
    }

    function adoptEarlyTurn(data) {
        if (!data || root.pendingStartTurn === "") return
        const prevPending = root.pendingStartTurn
        if (data.chat_id && root.chatId === "") root.chatId = data.chat_id
        if (data.turn && data.turn !== prevPending) {
            setTurnActive(data.turn, root.chatId || data.chat_id || root.pendingChatId)
            updateEntry(e => e.kind === "assistant" && e.turn === prevPending, { turn: data.turn })
            root.pendingStartTurn = ""
            root.pendingChatId = ""
        }
    }

    function handleActivity(data) {
        if (!data || !data.id) return
        if (!belongsToCurrentChat(data)) return
        adoptEarlyTurn(data)
        if (data.phase === "start") {
            const exists = entries.some(e => e.kind === "action" && e.actId === data.id)
            if (exists) return
            const actEntry = {
                id: nextId("act"),
                actId: data.id,
                turn: data.turn || activeTurn,
                kind: "action",
                tool: data.tool || "",
                title: data.title || data.tool || Lithic.tr("Working"),
                status: "running",
                ok: true,
                detail: "",
                startedMs: Date.now(),
                elapsedMs: 0
            }
            flushDeltaBuffer()
            let insertIdx = -1
            if (entries.length > 0) {
                const lastE = entries[entries.length - 1]
                if (lastE.kind === "assistant" && lastE.streaming && !(lastE.text || "").trim()) {
                    insertIdx = entries.length - 1
                } else if (lastE.kind === "assistant" && lastE.streaming) {
                    sealStreamingAssistant(data.turn || activeTurn)
                }
            }
            if (insertIdx >= 0) insertEntryAt(insertIdx, actEntry, false)
            else pushEntry(actEntry, false)
            return
        }
        if (data.phase === "done") {
            const now = Date.now()
            for (let i = 0; i < entries.length; ++i) {
                const e = entries[i]
                if (e.kind === "action" && e.actId === data.id) {
                    const elapsed = e.startedMs ? Math.max(0, now - e.startedMs) : 0
                    patchEntryAt(i, {
                        status: "done",
                        ok: data.ok !== false,
                        detail: data.detail || "",
                        title: data.title || e.title,
                        elapsedMs: elapsed
                    }, true)
                    scrollToEnd(false)
                    break
                }
            }
        }
    }

    function handleStream(data) {
        if (!data) return
        const turn = data.turn || ""
        const cid = data.chat_id || ""
        // Evaluate ownership BEFORE clearTurnActive() clears activeTurn!
        const isCurrent = belongsToCurrentChat(data)

        if (data.done) {
            if (turn) clearTurnActive(turn)
            if (!isCurrent) {
                if (cid && cid !== root.chatId && !data.canceled && !_deletedChats[cid]) {
                    const nextUnread = Object.assign({}, unreadChats)
                    nextUnread[cid] = true
                    unreadChats = nextUnread
                }
                loadChats(false)
                return
            }
        }
        if (!isCurrent) return
        adoptEarlyTurn(data)

        if (data.tool) {
            let matchedIdx = -1
            let alreadyDone = false
            for (let i = entries.length - 1; i >= 0; --i) {
                const e = entries[i]
                if (e.kind === "action" && e.tool === data.tool && (!turn || e.turn === turn)) {
                    if (e.status === "running") {
                        matchedIdx = i
                        break
                    }
                    alreadyDone = true
                }
            }
            if (matchedIdx >= 0) {
                patchEntryAt(matchedIdx, { status: "done", ok: data.ok !== false }, true)
                scrollToEnd(false)
            } else if (!alreadyDone) {
                sealStreamingAssistant(turn)
                pushEntry({
                    id: nextId("act"),
                    actId: nextId("stream-act"),
                    turn: turn || activeTurn,
                    kind: "action",
                    tool: data.tool,
                    title: data.tool,
                    status: "done",
                    ok: data.ok !== false,
                    detail: ""
                }, false)
            }
        }
        if (data.from) {
            updateEntry(
                e => e.kind === "assistant" && (e.turn === turn || (e.streaming && (e.turn === root.pendingStartTurn || !e.turn))) && e.from !== data.from,
                { from: data.from }
            )
        }
        if (data.delta) {
            appendDeltaBuffered(turn, data.delta, data.from || "")
        }
        if (data.show && data.show.items && data.show.items.length > 0) {
            sealStreamingAssistant(turn)
            pushEntry({ id: nextId("show"), kind: "show", turn: turn, show: data.show }, false)
        }
        if (data.plan && data.plan.id) {
            sealStreamingAssistant(turn)
            upsertPlan(data.plan, turn)
            if (data.plan.state === "done") refreshTimer.restart()
        }
        if (data.error) {
            sealStreamingAssistant(turn)
            pushEntry({ id: nextId("err"), kind: "error", turn: turn, text: Hikari.say(data.error) }, true)
        }
        if (data.done) {
            finishStreaming(turn, !!data.canceled || !!data.error, data.suggestions)
            if (root.pendingStartTurn !== "" && (cid === root.pendingChatId || !cid)) {
                root.pendingStartTurn = ""
                root.pendingChatId = ""
            }
            if (refreshTimer.running) {
                refreshTimer.stop()
                hikari.refresh()
            }
            loadChats(false)
        }
    }

    function upsertPlan(plan, turn) {
        const idx = entries.findIndex(e => e.kind === "plan" && e.plan && e.plan.id === plan.id)
        const normalized = Object.assign({ state: "planned" }, plan)
        const undoId = normalized.undo || ""
        const said = normalized.said || ""
        if (idx >= 0) {
            patchEntryAt(idx, {
                plan: normalized,
                undoId: undoId || entries[idx].undoId || "",
                said: said || entries[idx].said || ""
            }, true)
        } else {
            pushEntry({
                id: nextId("plan"),
                kind: "plan",
                turn: turn || activeTurn,
                plan: normalized,
                undoId: undoId,
                said: said
            }, true)
        }
    }

    function handleJobEvent(data) {
        if (!data || !data.job) return
        if (data.state === "planned" && root.open) {
            const exists = entries.some(e => e.kind === "plan" && e.plan && e.plan.id === data.job)
            if (!exists) {
                const gen = _openGen
                Hikari.call("ask.view", { id: data.job }, view => {
                    if (gen !== _openGen) return
                    if (view && view.id) upsertPlan(view, activeTurn)
                }, () => {})
            }
            return
        }
        const nextState = data.state === "gone" ? "dismissed" : data.state
        let matched = false
        for (let i = 0; i < entries.length; ++i) {
            const e = entries[i]
            if (e.kind === "plan" && e.plan && e.plan.id === data.job) {
                if (data.state === "gone" && e.plan.state === "failed") continue
                patchEntryAt(i, { plan: Object.assign({}, e.plan, { state: nextState }) }, false)
                matched = true
            }
        }
        if (matched) scheduleSave()
    }

    function applyPlan(id) {
        let alreadyRunning = false
        for (let i = 0; i < entries.length; ++i) {
            const e = entries[i]
            if (e.kind === "plan" && e.plan && e.plan.id === id) {
                if (e.plan.state === "running") { alreadyRunning = true; break }
                patchEntryAt(i, { plan: Object.assign({}, e.plan, { state: "running" }), said: "" }, false)
            }
        }
        if (alreadyRunning) return
        Hikari.call("ask.apply", { id: id }, res => {
            if (!res) return
            let matched = false
            for (let i = 0; i < entries.length; ++i) {
                const e = entries[i]
                if (e.kind === "plan" && e.plan && e.plan.id === id) {
                    patchEntryAt(i, {
                        plan: Object.assign({}, e.plan, { state: res.ok ? "done" : "failed" }),
                        undoId: res.undo || "",
                        said: res.said || ""
                    }, false)
                    matched = true
                }
            }
            if (res.ok) {
                hikari.refresh()
                hikari.notify(Hikari.say(res.said || Lithic.tr("Done.")),
                    res.undo ? Lithic.tr("Undo") : "",
                    res.undo ? () => root.undoPlan(res.undo) : null)
            } else {
                hikari.notify(Hikari.say(res.said || Lithic.tr("Could not apply the plan.")), "", null, { tone: "attention" })
            }
            if (matched) scheduleSave()
        }, err => {
            let matched = false
            for (let i = 0; i < entries.length; ++i) {
                const e = entries[i]
                if (e.kind === "plan" && e.plan && e.plan.id === id) {
                    patchEntryAt(i, {
                        plan: Object.assign({}, e.plan, { state: "failed" }),
                        said: err
                    }, false)
                    matched = true
                }
            }
            if (matched) scheduleSave()
        }, 600000)
    }

    function dismissPlan(id) {
        let matched = false
        for (let i = 0; i < entries.length; ++i) {
            const e = entries[i]
            if (e.kind === "plan" && e.plan && e.plan.id === id) {
                patchEntryAt(i, { plan: Object.assign({}, e.plan, { state: "dismissed" }) }, false)
                matched = true
            }
        }
        Hikari.call("ask.drop", { id: id }, () => {}, () => {})
        if (matched) scheduleSave()
    }

    function undoPlan(id) {
        let alreadyRunning = false
        for (let i = 0; i < entries.length; ++i) {
            const e = entries[i]
            if (e.kind === "plan" && (e.undoId === id || (e.plan && e.plan.id === id))) {
                if (e.plan && e.plan.state === "running") { alreadyRunning = true; break }
                patchEntryAt(i, { plan: Object.assign({}, e.plan, { state: "running" }) }, false)
            }
        }
        if (alreadyRunning) return
        Hikari.call("ask.undo", { id: id }, res => {
            if (!res) return
            let matched = false
            for (let i = 0; i < entries.length; ++i) {
                const e = entries[i]
                if (e.kind === "plan" && (e.undoId === id || (e.plan && e.plan.id === id))) {
                    patchEntryAt(i, {
                        plan: Object.assign({}, e.plan, { state: res.ok ? "back" : "done" }),
                        said: res.said || ""
                    }, false)
                    matched = true
                }
            }
            if (res.ok) {
                hikari.refresh()
                hikari.notify(Hikari.say(res.said || Lithic.tr("Undone.")))
            } else {
                hikari.notify(Hikari.say(res.said || Lithic.tr("Could not undo that change.")), "", null, { tone: "attention" })
            }
            if (matched) scheduleSave()
        }, err => {
            for (let i = 0; i < entries.length; ++i) {
                const e = entries[i]
                if (e.kind === "plan" && (e.undoId === id || (e.plan && e.plan.id === id))) {
                    patchEntryAt(i, { plan: Object.assign({}, e.plan, { state: "done" }) }, false)
                }
            }
            hikari.notify(err, "", null, { tone: "attention" })
        }, 600000)
    }

    function redoPlan(id) {
        let alreadyRunning = false
        for (let i = 0; i < entries.length; ++i) {
            const e = entries[i]
            if (e.kind === "plan" && e.plan && (e.plan.id === id || e.undoId === id)) {
                if (e.plan.state === "running") { alreadyRunning = true; break }
                patchEntryAt(i, { plan: Object.assign({}, e.plan, { state: "running" }) }, false)
            }
        }
        if (alreadyRunning) return
        Hikari.call("ask.again", { id: id }, res => {
            if (!res) return
            let matched = false
            for (let i = 0; i < entries.length; ++i) {
                const e = entries[i]
                if (e.kind === "plan" && e.plan && (e.plan.id === id || e.undoId === id)) {
                    const nextId = (res.ok && (res.id || res.undo)) ? (res.id || res.undo) : e.plan.id
                    patchEntryAt(i, {
                        plan: Object.assign({}, e.plan, { id: nextId, state: res.ok ? "done" : "back" }),
                        undoId: res.ok ? (res.undo || res.id || "") : (e.undoId || ""),
                        said: res.said || ""
                    }, false)
                    matched = true
                }
            }
            if (res.ok) {
                hikari.refresh()
                hikari.notify(Hikari.say(res.said || Lithic.tr("Done.")))
            } else {
                hikari.notify(Hikari.say(res.said || Lithic.tr("Could not redo that change.")), "", null, { tone: "attention" })
            }
            if (matched) scheduleSave()
        }, err => {
            for (let i = 0; i < entries.length; ++i) {
                const e = entries[i]
                if (e.kind === "plan" && e.plan && (e.plan.id === id || e.undoId === id)) {
                    patchEntryAt(i, { plan: Object.assign({}, e.plan, { state: "back" }) }, false)
                }
            }
            hikari.notify(err, "", null, { tone: "attention" })
        }, 600000)
    }

    onOpenChanged: {
        if (open) {
            loadModels()
            if (!historyLoaded) loadChats(true)
            else if (Hikari.daemonState === "live") {
                Hikari.call("ask.chats.active", {}, res => {
                    if (res && Array.isArray(res.turns)) handleActiveTurnsEvent(res)
                }, () => {})
            }
            Qt.callLater(focusInput)
        } else {
            modelsOpen = false
        }
    }

    Timer {
        id: saveTimer
        interval: 250
        onTriggered: root.saveChat()
    }

    Shortcut {
        sequence: "Ctrl+N"
        enabled: root.open
        onActivated: root.startNewChat()
    }
    Shortcut {
        sequence: "Ctrl+H"
        enabled: root.open
        onActivated: {
            root.modelsOpen = false
            root.historyOpen = !root.historyOpen
            if (root.historyOpen) root.loadChats(false)
        }
    }

    // Swallow clicks so nothing passes through in overlay mode.
    MouseArea { anchors.fill: parent; enabled: root.open; acceptedButtons: Qt.AllButtons; hoverEnabled: false }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        // ── Quiet Header (aligned with Sidebar & Masthead) ──
        Item {
            Layout.fillWidth: true
            Layout.preferredHeight: root.engraved ? 40 : 46

            RowLayout {
                anchors.fill: parent
                anchors.leftMargin: LithicTokens.space.s3
                anchors.rightMargin: LithicTokens.space.s1
                spacing: LithicTokens.space.s2

                AskMascot {
                    visible: !root.historyOpen
                    size: 22
                    working: root.busy
                }
                Glyph {
                    visible: root.historyOpen
                    name: "history"
                    size: 16
                    ink: hikari.tone.accent
                }
                Label {
                    text: root.historyOpen ? Lithic.tr("History") : Lithic.tr("Ryoni")
                    typeRole: root.engraved ? "group" : "section"
                    inkRole: "fg"
                    stamp: root.engraved
                }
                Label {
                    visible: !root.historyOpen && (root.chatTitle !== "" || root.contextLabel !== "")
                    Layout.fillWidth: true
                    text: "·  " + (root.chatTitle !== "" ? root.chatTitle : root.contextLabel)
                    typeRole: "monoSm"
                    inkRole: "fg3"
                    elide: Text.ElideRight
                    maximumLineCount: 1
                }
                Label {
                    visible: root.historyOpen
                    Layout.fillWidth: true
                    text: root.pad2(root.filteredChats.length)
                    typeRole: "monoSm"
                    inkRole: "fg3"
                }
                Item {
                    visible: !root.historyOpen && root.chatTitle === "" && root.contextLabel === ""
                    Layout.fillWidth: true
                }

                Item {
                    width: 32
                    height: 32
                    IconButton {
                        objectName: "ryoniHistoryToggle"
                        anchors.centerIn: parent
                        small: true
                        glyph: root.historyOpen ? "arrow_back" : "history"
                        kind: "quiet"
                        accessibleName: root.historyOpen ? Lithic.tr("Back to chat") : Lithic.tr("Chat history")
                        onClicked: {
                            root.modelsOpen = false
                            root.historyOpen = !root.historyOpen
                            if (root.historyOpen) root.loadChats(false)
                        }
                    }
                    CutRect {
                        visible: !root.historyOpen && (root.bgRunningCount > 0 || root.unreadCount > 0)
                        anchors.top: parent.top
                        anchors.right: parent.right
                        anchors.topMargin: 3
                        anchors.rightMargin: 3
                        width: root.bgRunningCount > 0 ? 14 : 8
                        height: root.bgRunningCount > 0 ? 14 : 8
                        part: "badge"
                        fill: root.bgRunningCount > 0 ? Lithic.lapis : Lithic.jade
                        strokeWidth: 0
                        Label {
                            visible: root.bgRunningCount > 0
                            anchors.centerIn: parent
                            text: String(Math.min(9, root.bgRunningCount))
                            typeRole: "monoSm"
                            font.pixelSize: 9
                            ink: Lithic.ground
                        }
                    }
                }

                IconButton {
                    objectName: "ryoniClear"
                    small: true
                    glyph: "add"
                    accessibleName: Lithic.tr("New chat")
                    visible: entriesModel.count > 0 || root.historyOpen || root.chatId !== ""
                    onClicked: root.startNewChat()
                }
                IconButton {
                    objectName: "ryoniClose"
                    small: true
                    glyph: "close"
                    accessibleName: Lithic.tr("Close Ryoni")
                    onClicked: root.closeRequested()
                }
            }

            Rectangle {
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                anchors.leftMargin: LithicTokens.space.s3
                anchors.rightMargin: LithicTokens.space.s3
                height: 1
                color: hikari.tone.guide
            }
        }

        // ── Main Content Stack (History ↔ Conversation + Unfolding Model Picker) ──
        Item {
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true

            // ── Chat History View ──
            ColumnLayout {
                id: historyView
                objectName: "ryoniHistoryList"
                anchors.fill: parent
                spacing: 0
                visible: opacity > 0.01
                opacity: root.historyOpen ? 1 : 0
                Behavior on opacity {
                    NumberAnimation {
                        duration: Lithic.duration(Lithic.style.motion.effects)
                        easing.type: Easing.OutCubic
                    }
                }

                Item {
                    Layout.fillWidth: true
                    Layout.preferredHeight: 50
                    CutRect {
                        anchors.fill: parent
                        anchors.leftMargin: LithicTokens.space.s3
                        anchors.rightMargin: LithicTokens.space.s3
                        anchors.topMargin: LithicTokens.space.s2
                        anchors.bottomMargin: LithicTokens.space.s1
                        part: "search"
                        fill: Lithic.field
                        strokeWidth: 1
                        strokeColor: histSearch.activeFocus ? hikari.tone.accent : Lithic.vein
                        ChiselColorBehavior on strokeColor { duration: Lithic.style.motion.focusIn }

                        RowLayout {
                            anchors.fill: parent
                            anchors.leftMargin: 10
                            anchors.rightMargin: 4
                            spacing: 6
                            Glyph { name: "search"; size: 15; ink: Lithic.fg3 }
                            Item {
                                Layout.fillWidth: true
                                Layout.fillHeight: true
                                TextInput {
                                    id: histSearch
                                    anchors.fill: parent
                                    verticalAlignment: TextInput.AlignVCenter
                                    Component.onCompleted: text = root.historyQuery
                                    onTextChanged: if (root.historyQuery !== text) root.historyQuery = text
                                    Keys.onEscapePressed: {
                                        if (root.historyQuery !== "") root.historyQuery = ""
                                        else root.historyOpen = false
                                    }
                                    color: Lithic.fg
                                    selectionColor: Lithic.sel
                                    selectedTextColor: Lithic.onSel
                                    font.family: Lithic.typeStyle("detail").family
                                    font.pixelSize: Lithic.typeStyle("detail").pixelSize
                                    clip: true
                                }
                                Label {
                                    anchors.left: parent.left
                                    anchors.verticalCenter: parent.verticalCenter
                                    visible: histSearch.text === ""
                                    text: Lithic.tr("Filter conversations")
                                    typeRole: "detail"
                                    inkRole: "fg3"
                                }
                            }
                            IconButton {
                                visible: root.historyQuery !== ""
                                glyph: "close"
                                accessibleName: Lithic.tr("Clear filter")
                                onClicked: root.historyQuery = ""
                            }
                        }
                    }
                }

                Item {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    clip: true

                    Flickable {
                        id: historyFlick
                        anchors.fill: parent
                        anchors.leftMargin: LithicTokens.space.s3
                        anchors.rightMargin: historyRail.visible ? LithicTokens.space.s3 + 8 : LithicTokens.space.s3
                        clip: true
                        contentWidth: width
                        contentHeight: historyCol.implicitHeight + LithicTokens.space.s4
                        boundsBehavior: Flickable.StopAtBounds

                        Column {
                            id: historyCol
                            width: historyFlick.width
                            topPadding: LithicTokens.space.s2
                            bottomPadding: LithicTokens.space.s3
                            spacing: LithicTokens.space.s2

                            Empty {
                                width: historyCol.width
                                visible: root.filteredChats.length === 0
                                glyph: "history"
                                title: root.historyQuery ? Lithic.tr("No matching chats") : Lithic.tr("No saved chats")
                                body: root.historyQuery
                                    ? Lithic.tr("Try a different search term.")
                                    : Lithic.tr("Conversations you start here keep running and save automatically.")
                            }

                            Repeater {
                                model: root.filteredChats
                                delegate: CutRect {
                                    id: chatRow
                                    required property var modelData
                                    readonly property bool current: root.chatId !== "" && modelData.id === root.chatId
                                    readonly property bool running: root.isChatRunning(modelData.id)
                                    readonly property bool unread: !!root.unreadChats[modelData.id]
                                    width: historyCol.width
                                    implicitHeight: chatRowContent.implicitHeight + LithicTokens.space.s2 * 2 + (chatRow.running ? 4 : 0)
                                    part: "row"
                                    fill: chatRow.current ? Lithic.container
                                        : chatRowArea.containsMouse ? hikari.tone.hover
                                        : Lithic.paint("card")
                                    strokeWidth: 1
                                    strokeColor: chatRow.running ? Lithic.alpha(Lithic.lapis, 0.55) : Lithic.paint("cardStroke")
                                    ChiselColorBehavior on fill { duration: Lithic.style.motion.hoverIn }

                                    BladeProgress {
                                        visible: chatRow.running
                                        anchors.left: parent.left
                                        anchors.right: parent.right
                                        anchors.top: parent.top
                                        anchors.leftMargin: 6
                                        anchors.rightMargin: 6
                                        anchors.topMargin: 2
                                        height: 2
                                        active: chatRow.running && root.historyOpen && hikari.active
                                        indeterminate: true
                                    }

                                    MouseArea {
                                        id: chatRowArea
                                        anchors.fill: parent
                                        hoverEnabled: true
                                        cursorShape: Qt.PointingHandCursor
                                        onClicked: root.openChat(chatRow.modelData.id)
                                    }

                                    RowLayout {
                                        id: chatRowContent
                                        anchors.left: parent.left
                                        anchors.right: parent.right
                                        anchors.verticalCenter: parent.verticalCenter
                                        anchors.leftMargin: LithicTokens.space.s3
                                        anchors.rightMargin: LithicTokens.space.s1
                                        spacing: LithicTokens.space.s2

                                        AskMascot {
                                            visible: chatRow.running
                                            size: 22
                                            working: chatRow.running && root.historyOpen
                                        }
                                        CutRect {
                                            visible: !chatRow.running && chatRow.unread
                                            width: 8
                                            height: 8
                                            part: "badge"
                                            fill: Lithic.jade
                                            strokeWidth: 0
                                        }

                                        ColumnLayout {
                                            Layout.fillWidth: true
                                            spacing: 2
                                            Label {
                                                Layout.fillWidth: true
                                                text: chatRow.modelData.title || Lithic.tr("New chat")
                                                typeRole: "row"
                                                font.weight: chatRow.current || chatRow.unread ? Font.DemiBold : Font.Normal
                                                ink: chatRow.current ? Lithic.containerInk : Lithic.fg
                                                elide: Text.ElideRight
                                                maximumLineCount: 1
                                            }
                                            Label {
                                                Layout.fillWidth: true
                                                visible: chatRow.running || (chatRow.modelData.preview || "") !== ""
                                                text: chatRow.running
                                                    ? Lithic.tr("Working in background…")
                                                    : (chatRow.modelData.preview || "")
                                                typeRole: "detail"
                                                ink: chatRow.running ? Lithic.lapis : Lithic.fg2
                                                elide: Text.ElideRight
                                                maximumLineCount: 1
                                            }
                                            Label {
                                                Layout.fillWidth: true
                                                text: (chatRow.modelData.context_label ? chatRow.modelData.context_label + " · " : "")
                                                    + root.relativeTime(chatRow.modelData.updated)
                                                typeRole: "monoSm"
                                                inkRole: "fg3"
                                                elide: Text.ElideRight
                                            }
                                        }

                                        IconButton {
                                            small: true
                                            glyph: "delete_outline"
                                            opacity: chatRowArea.containsMouse || chatRow.current ? 0.9 : 0.45
                                            accessibleName: Lithic.tr("Delete chat")
                                            onClicked: root.deleteChat(chatRow.modelData.id)
                                            ChiselNumberBehavior on opacity { duration: Lithic.style.motion.hoverIn }
                                        }
                                    }
                                }
                            }
                        }
                    }

                    ScrollRail {
                        id: historyRail
                        anchors.right: parent.right
                        anchors.rightMargin: 2
                        anchors.top: parent.top
                        anchors.bottom: parent.bottom
                        anchors.topMargin: LithicTokens.space.s2
                        anchors.bottomMargin: LithicTokens.space.s2
                        flickable: historyFlick
                    }
                }
            }

            // ── Conversation Timeline ──
            Item {
                anchors.fill: parent
                visible: opacity > 0.01
                opacity: root.historyOpen ? 0 : 1
                Behavior on opacity {
                    NumberAnimation {
                        duration: Lithic.duration(Lithic.style.motion.effects)
                        easing.type: Easing.OutCubic
                    }
                }

                Flickable {
                    id: feed
                    property bool _autoScrolling: false
                    anchors.fill: parent
                    anchors.leftMargin: LithicTokens.space.s3
                    anchors.rightMargin: feedRail.visible ? LithicTokens.space.s3 + 8 : LithicTokens.space.s3
                    clip: true
                    contentWidth: width
                    contentHeight: feedCol.implicitHeight + LithicTokens.space.s3
                    boundsBehavior: Flickable.StopAtBounds

                    onContentHeightChanged: {
                        if (root.stickToBottom && contentHeight > height) {
                            _autoScrolling = true
                            contentY = contentHeight - height
                            _autoScrolling = false
                        }
                    }

                    onContentYChanged: {
                        if (_autoScrolling) return
                        if (dragging || flicking) {
                            const dist = contentHeight - (contentY + height)
                            root.stickToBottom = dist < 48
                        }
                    }

                    onMovementEnded: {
                        const dist = contentHeight - (contentY + height)
                        root.stickToBottom = dist < 48
                    }

                    Behavior on contentY {
                        enabled: !feed.dragging && !feed.flicking && !Lithic.reduceMotion
                        NumberAnimation {
                            duration: Lithic.duration(160)
                            easing.type: Easing.OutCubic
                        }
                    }

                    Column {
                        id: feedCol
                        width: feed.width
                        topPadding: LithicTokens.space.s3
                        bottomPadding: LithicTokens.space.s3
                        spacing: LithicTokens.space.s3

                        // ── Refined Empty State with Ryoni Mascot ──
                        ColumnLayout {
                            visible: entriesModel.count === 0
                            width: feedCol.width
                            spacing: LithicTokens.space.s3

                            RowLayout {
                                Layout.fillWidth: true
                                Layout.topMargin: LithicTokens.space.s3
                                spacing: LithicTokens.space.s3

                                AskMascot {
                                    size: 44
                                    breathe: entriesModel.count === 0 && root.open && !root.historyOpen
                                    Layout.alignment: Qt.AlignTop
                                }

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: LithicTokens.space.s1
                                    Label {
                                        Layout.fillWidth: true
                                        text: root.onGamePage && root.contextLabel
                                            ? root.contextLabel
                                            : Lithic.tr("Ask Ryoni")
                                        typeRole: "title"
                                        inkRole: "fg"
                                        wrapMode: Text.Wrap
                                    }
                                    Label {
                                        Layout.fillWidth: true
                                        text: root.onGamePage
                                            ? Lithic.tr("Diagnose crashes, install dependencies, edit configs, verify launches, optimize, or manage mods.")
                                            : Lithic.tr("Fix failing games, inspect Wine prefixes and dependencies, optimize settings, or manage mods.")
                                        typeRole: "body"
                                        inkRole: "fg2"
                                        wrapMode: Text.Wrap
                                    }
                                }
                            }

                            Slab {
                                Layout.fillWidth: true
                                inset: 0

                                Column {
                                    width: parent.width
                                    Repeater {
                                        model: root.quickPrompts
                                        delegate: Item {
                                            id: promptItem
                                            required property var modelData
                                            required property int index
                                            width: parent.width
                                            height: 52

                                            Rectangle {
                                                anchors.fill: parent
                                                color: promptArea.containsMouse ? hikari.tone.hover : "transparent"
                                                ChiselColorBehavior on color { duration: Lithic.style.motion.hoverIn }
                                            }
                                            Rectangle {
                                                visible: promptItem.index > 0
                                                anchors.left: parent.left
                                                anchors.right: parent.right
                                                anchors.top: parent.top
                                                anchors.leftMargin: LithicTokens.space.s3
                                                anchors.rightMargin: LithicTokens.space.s3
                                                height: 1
                                                color: Lithic.vein
                                            }
                                            RowLayout {
                                                anchors.fill: parent
                                                anchors.leftMargin: LithicTokens.space.s3
                                                anchors.rightMargin: LithicTokens.space.s2
                                                spacing: LithicTokens.space.s2
                                                Glyph {
                                                    name: promptItem.modelData.glyph
                                                    size: 17
                                                    ink: hikari.tone.accent
                                                }
                                                ColumnLayout {
                                                    Layout.fillWidth: true
                                                    spacing: 1
                                                    Label {
                                                        Layout.fillWidth: true
                                                        text: promptItem.modelData.text
                                                        typeRole: "row"
                                                        inkRole: "fg"
                                                        elide: Text.ElideRight
                                                    }
                                                    Label {
                                                        Layout.fillWidth: true
                                                        text: promptItem.modelData.hint || ""
                                                        typeRole: "monoSm"
                                                        inkRole: "fg3"
                                                        elide: Text.ElideRight
                                                    }
                                                }
                                                Glyph {
                                                    name: "chevron_right"
                                                    size: 16
                                                    ink: promptArea.containsMouse ? Lithic.fg : Lithic.fg3
                                                    transform: Translate {
                                                        x: promptArea.containsMouse ? 3 : 0
                                                        ChiselNumberBehavior on x { mark: true }
                                                    }
                                                }
                                            }
                                            MouseArea {
                                                id: promptArea
                                                anchors.fill: parent
                                                hoverEnabled: true
                                                cursorShape: Qt.PointingHandCursor
                                                onClicked: root.sendPrompt(promptItem.modelData.text)
                                            }
                                        }
                                    }
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                text: Lithic.tr("Reversible fixes apply with one-click Undo. Destructive actions always ask first.")
                                typeRole: "detail"
                                inkRole: "fg3"
                                wrapMode: Text.Wrap
                            }
                        }

                        // ── Entry kind components (instantiated lazily by Loader per row) ──
                        Component {
                            id: userEntryComp
                            Item {
                                id: userBlock
                                readonly property var entryRoot: parent.entryRoot
                                width: parent.width
                                implicitHeight: userPlate.implicitHeight

                                HoverHandler { id: userHover }

                                IconButton {
                                    id: editPromptBtn
                                    anchors.right: userPlate.left
                                    anchors.rightMargin: 4
                                    anchors.verticalCenter: userPlate.verticalCenter
                                    small: true
                                    glyph: "edit"
                                    opacity: userHover.hovered ? 0.85 : 0
                                    visible: opacity > 0.01
                                    accessibleName: Lithic.tr("Edit prompt")
                                    onClicked: root.editAndResend(userBlock.entryRoot.itemData.text)
                                    ChiselNumberBehavior on opacity { duration: Lithic.style.motion.hoverIn }
                                }

                                CutRect {
                                    id: userPlate
                                    anchors.right: parent.right
                                    readonly property real maxBubbleW: Math.max(120, parent.width * 0.86)
                                    width: Math.min(maxBubbleW, userMeasure.implicitWidth + 28)
                                    implicitHeight: userText.implicitHeight + 18
                                    part: "card"
                                    fill: Lithic.paint("buttonTonal")
                                    strokeWidth: 0

                                    Text {
                                        id: userMeasure
                                        visible: false
                                        text: userBlock.entryRoot.itemData.text || ""
                                        font.family: Lithic.typeStyle("body").family
                                        font.pixelSize: Lithic.typeStyle("body").pixelSize
                                    }
                                    Label {
                                        id: userText
                                        x: 14
                                        y: 9
                                        width: parent.width - 28
                                        text: userBlock.entryRoot.itemData.text || ""
                                        typeRole: "body"
                                        ink: Lithic.paint("buttonTonalInk")
                                        wrapMode: Text.Wrap
                                    }
                                }
                            }
                        }

                        Component {
                            id: actionEntryComp
                            Item {
                                id: actionRow
                                readonly property var entryRoot: parent.entryRoot
                                readonly property bool expanded: !!root.expandedActions[entryRoot.entryId]
                                readonly property bool hasDetail: (entryRoot.itemData.detail || "") !== ""
                                readonly property bool isRunning: entryRoot.itemData.status === "running"
                                readonly property string durationLabel: {
                                    const ms = Number(entryRoot.itemData.elapsedMs || 0)
                                    if (ms <= 0 || isRunning) return ""
                                    return ms < 1000 ? ms + "ms" : (ms / 1000).toFixed(1) + "s"
                                }
                                width: parent.width
                                implicitHeight: actionHead.implicitHeight + actionDetailWrap.height

                                Rectangle {
                                    visible: actionRow.entryRoot.prevIsAction
                                    x: 7
                                    y: -LithicTokens.space.s3
                                    width: 1
                                    height: LithicTokens.space.s3 + 6
                                    color: hikari.tone.guide
                                }
                                Rectangle {
                                    visible: actionRow.entryRoot.nextIsAction
                                    x: 7
                                    y: 16
                                    width: 1
                                    height: Math.max(0, parent.height - 16)
                                    color: hikari.tone.guide
                                }

                                Item {
                                    id: actionHead
                                    width: parent.width
                                    implicitHeight: 22
                                    RowLayout {
                                        anchors.fill: parent
                                        spacing: LithicTokens.space.s2

                                        Item {
                                            width: 15
                                            height: 15
                                            Working {
                                                anchors.centerIn: parent
                                                visible: actionRow.isRunning
                                                active: visible && hikari.active
                                                size: 13
                                                ink: root.toolTint(actionRow.entryRoot.itemData.tool)
                                            }
                                            Flake {
                                                anchors.centerIn: parent
                                                visible: !actionRow.isRunning
                                                tone: actionRow.entryRoot.itemData.ok ? "alive" : "failed"
                                                fillFraction: 1
                                            }
                                        }

                                        Glyph {
                                            name: root.toolGlyph(actionRow.entryRoot.itemData.tool)
                                            size: 13
                                            ink: actionRow.isRunning ? root.toolTint(actionRow.entryRoot.itemData.tool) : Lithic.fg3
                                        }

                                        Label {
                                            Layout.fillWidth: true
                                            text: actionRow.entryRoot.itemData.title || actionRow.entryRoot.itemData.tool || ""
                                            typeRole: "detail"
                                            font.weight: actionRow.isRunning ? Font.Medium : Font.Normal
                                            inkRole: actionRow.isRunning ? "fg" : "fg2"
                                            elide: Text.ElideRight
                                        }

                                        Label {
                                            visible: actionRow.durationLabel !== ""
                                            text: actionRow.durationLabel
                                            typeRole: "monoSm"
                                            inkRole: "fg3"
                                        }

                                        Glyph {
                                            visible: actionRow.hasDetail
                                            name: "expand_more"
                                            size: 14
                                            ink: Lithic.fg3
                                            rotation: actionRow.expanded ? 180 : 0
                                            Behavior on rotation {
                                                NumberAnimation {
                                                    duration: Lithic.duration(Lithic.style.motion.spatialFast)
                                                    easing.type: Easing.BezierSpline
                                                    easing.bezierCurve: Lithic.curveMark
                                                }
                                            }
                                        }
                                    }
                                    MouseArea {
                                        anchors.fill: parent
                                        enabled: actionRow.hasDetail
                                        cursorShape: actionRow.hasDetail ? Qt.PointingHandCursor : Qt.ArrowCursor
                                        onClicked: root.toggleActionExpanded(actionRow.entryRoot.entryId)
                                    }
                                }

                                Item {
                                    id: actionDetailWrap
                                    y: actionHead.implicitHeight
                                    x: 20
                                    width: parent.width - x
                                    readonly property real targetH: actionRow.expanded && actionRow.hasDetail ? actionDetailBox.implicitHeight + LithicTokens.space.s1 : 0
                                    height: targetH
                                    visible: height > 1
                                    clip: true
                                    layer.enabled: height > 1 && height < actionDetailBox.implicitHeight + LithicTokens.space.s1
                                    Behavior on height {
                                        NumberAnimation {
                                            duration: Lithic.duration(Lithic.style.motion.spatialFast)
                                            easing.type: Easing.BezierSpline
                                            easing.bezierCurve: Lithic.curveMove
                                        }
                                    }
                                    CutRect {
                                        id: actionDetailBox
                                        y: LithicTokens.space.s1
                                        width: parent.width
                                        implicitHeight: actionDetailText.implicitHeight + LithicTokens.space.s2 * 2
                                        part: "row"
                                        fill: Lithic.stone1
                                        strokeWidth: 1
                                        strokeColor: Lithic.vein
                                        Label {
                                            id: actionDetailText
                                            anchors.left: parent.left
                                            anchors.right: parent.right
                                            anchors.top: parent.top
                                            anchors.margins: LithicTokens.space.s2
                                            text: actionRow.entryRoot.itemData.detail || ""
                                            typeRole: "monoSm"
                                            inkRole: "fg2"
                                            wrapMode: Text.Wrap
                                        }
                                    }
                                }
                            }
                        }

                        Component {
                            id: assistantEntryComp
                            ColumnLayout {
                                id: assistantBlock
                                readonly property var entryRoot: parent.entryRoot
                                property bool copied: false
                                visible: entryRoot.liveText !== ""
                                width: parent.width
                                spacing: LithicTokens.space.s2

                                Timer {
                                    id: copyReset
                                    interval: 1600
                                    onTriggered: assistantBlock.copied = false
                                }

                                AskMarkdown {
                                    Layout.fillWidth: true
                                    text: assistantBlock.entryRoot.liveText
                                    caret: assistantBlock.entryRoot.streaming
                                    onCopyCode: code => {
                                        Hikari.copy(code)
                                        hikari.notify(Lithic.tr("Code copied."))
                                    }
                                    onLink: url => Hikari.openUrl(url)
                                }

                                RowLayout {
                                    visible: !assistantBlock.entryRoot.streaming
                                    Layout.fillWidth: true
                                    spacing: LithicTokens.space.s1
                                    Label {
                                        text: assistantBlock.entryRoot.itemData.from || root.modelLabel
                                        typeRole: "monoSm"
                                        inkRole: "fg3"
                                    }
                                    Rectangle {
                                        Layout.fillWidth: true
                                        height: 1
                                        color: hikari.tone.guide
                                    }
                                    IconButton {
                                        small: true
                                        visible: assistantBlock.entryRoot.isLastAssistant && !root.busy
                                        glyph: "refresh"
                                        accessibleName: Lithic.tr("Regenerate reply")
                                        onClicked: root.regenerateLast()
                                    }
                                    IconButton {
                                        small: true
                                        glyph: assistantBlock.copied ? "check" : "content_copy"
                                        accessibleName: assistantBlock.copied ? Lithic.tr("Copied") : Lithic.tr("Copy reply")
                                        onClicked: {
                                            Hikari.copy(assistantBlock.entryRoot.liveText)
                                            assistantBlock.copied = true
                                            copyReset.restart()
                                            hikari.notify(Lithic.tr("Copied."))
                                        }
                                    }
                                }
                            }
                        }

                        Component {
                            id: showEntryComp
                            CutRect {
                                id: showCard
                                readonly property var entryRoot: parent.entryRoot
                                readonly property var items: (entryRoot.itemData.show && entryRoot.itemData.show.items) || []
                                readonly property bool multi: items.length > 1
                                visible: items.length > 0
                                width: parent.width
                                implicitHeight: showCol.implicitHeight
                                part: "row"
                                fill: Lithic.paint("card")
                                strokeWidth: 1
                                strokeColor: Lithic.paint("cardStroke")

                                Column {
                                    id: showCol
                                    width: parent.width

                                    Item {
                                        visible: showCard.multi && !!((showCard.entryRoot.itemData.show && showCard.entryRoot.itemData.show.title) || "")
                                        width: parent.width
                                        height: 26
                                        Label {
                                            anchors.left: parent.left
                                            anchors.right: parent.right
                                            anchors.verticalCenter: parent.verticalCenter
                                            anchors.leftMargin: LithicTokens.space.s3
                                            anchors.rightMargin: LithicTokens.space.s3
                                            text: (showCard.entryRoot.itemData.show && showCard.entryRoot.itemData.show.title) || ""
                                            typeRole: "monoSm"
                                            inkRole: "fg3"
                                            elide: Text.ElideRight
                                        }
                                    }

                                    Repeater {
                                        model: showCard.items
                                        delegate: Item {
                                            id: showRow
                                            required property var modelData
                                            required property int index
                                            width: parent.width
                                            height: 36

                                            Rectangle {
                                                anchors.fill: parent
                                                color: showArea.containsMouse ? hikari.tone.hover : "transparent"
                                                ChiselColorBehavior on color { duration: Lithic.style.motion.hoverIn }
                                            }
                                            Rectangle {
                                                visible: showCard.multi || showRow.index > 0
                                                anchors.left: parent.left
                                                anchors.right: parent.right
                                                anchors.top: parent.top
                                                anchors.leftMargin: LithicTokens.space.s2
                                                anchors.rightMargin: LithicTokens.space.s2
                                                height: 1
                                                color: Lithic.vein
                                            }

                                            RowLayout {
                                                anchors.fill: parent
                                                anchors.leftMargin: LithicTokens.space.s3
                                                anchors.rightMargin: LithicTokens.space.s2
                                                spacing: LithicTokens.space.s2

                                                Glyph {
                                                    name: "sports_esports"
                                                    size: 15
                                                    ink: hikari.tone.accent
                                                }
                                                Label {
                                                    text: showRow.modelData.label || ""
                                                    typeRole: "detail"
                                                    font.weight: Font.Medium
                                                    inkRole: "fg"
                                                    elide: Text.ElideRight
                                                    Layout.maximumWidth: parent.width * 0.55
                                                }
                                                Label {
                                                    Layout.fillWidth: true
                                                    visible: (showRow.modelData.detail || "") !== ""
                                                    text: "· " + (showRow.modelData.detail || "")
                                                    typeRole: "monoSm"
                                                    inkRole: "fg3"
                                                    elide: Text.ElideRight
                                                }
                                                Glyph {
                                                    name: "chevron_right"
                                                    size: 15
                                                    ink: showArea.containsMouse ? Lithic.fg : Lithic.fg3
                                                }
                                            }

                                            MouseArea {
                                                id: showArea
                                                anchors.fill: parent
                                                hoverEnabled: true
                                                cursorShape: Qt.PointingHandCursor
                                                onClicked: if (showRow.modelData.target) hikari.navigate(showRow.modelData.target)
                                            }
                                        }
                                    }
                                }
                            }
                        }

                        Component {
                            id: planEntryComp
                            CutRect {
                                id: planCard
                                readonly property var entryRoot: parent.entryRoot
                                readonly property var p: entryRoot.itemData.plan || ({})
                                readonly property string state: p.state || "planned"
                                readonly property string t: root.planTone(state, !!p.warn)
                                readonly property color accentInk: root.mineralColor(t)
                                readonly property bool isReceipt: state === "done" || state === "back" || state === "dismissed" || state === "failed"
                                readonly property bool hasDetails: ((p.rows || []).length > 0 && state !== "dismissed")
                                    || ((p.note || "") !== "")
                                    || (state === "failed" && (entryRoot.itemData.said || "") !== "")
                                readonly property bool detailsExpanded: !isReceipt || !!root.expandedPlans[entryRoot.entryId]
                                readonly property string summaryTag: isReceipt ? root.planSummaryTag(p) : ""
                                readonly property string statusGlyph: state === "done" ? "check_circle"
                                    : state === "failed" ? "error"
                                    : state === "back" ? "undo"
                                    : state === "dismissed" ? "cancel"
                                    : p.warn ? "warning" : "pending_actions"

                                visible: !!p.id
                                width: parent.width
                                implicitHeight: planBody.implicitHeight + (isReceipt ? 12 : 20)
                                part: isReceipt ? "row" : "card"
                                fill: Lithic.paint("card")
                                strokeWidth: 1
                                strokeColor: state === "planned" && p.warn
                                    ? Lithic.alpha(Lithic.amber, 0.55)
                                    : state === "failed"
                                        ? Lithic.alpha(Lithic.jasper, 0.5)
                                        : Lithic.paint("cardStroke")

                                Rectangle {
                                    x: 5
                                    y: 7
                                    width: 3
                                    height: Math.max(10, parent.height - 14)
                                    radius: Lithic.style.shape === "round" ? 1.5 : 0
                                    color: planCard.accentInk
                                }

                                ColumnLayout {
                                    id: planBody
                                    anchors.left: parent.left
                                    anchors.right: parent.right
                                    anchors.top: parent.top
                                    anchors.leftMargin: 15
                                    anchors.rightMargin: LithicTokens.space.s2 + 2
                                    anchors.topMargin: planCard.isReceipt ? 6 : 10
                                    spacing: planCard.isReceipt ? 4 : LithicTokens.space.s2

                                    Item {
                                        Layout.fillWidth: true
                                        implicitHeight: planHeaderRow.implicitHeight

                                        MouseArea {
                                            anchors.fill: parent
                                            enabled: planCard.isReceipt && planCard.hasDetails
                                            cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                                            onClicked: root.togglePlanExpanded(planCard.entryRoot.entryId)
                                        }

                                        RowLayout {
                                            id: planHeaderRow
                                            anchors.left: parent.left
                                            anchors.right: parent.right
                                            spacing: 6

                                            Working {
                                                visible: planCard.state === "running"
                                                active: visible && hikari.active
                                                size: 14
                                                ink: planCard.accentInk
                                            }
                                            Glyph {
                                                visible: planCard.state !== "running"
                                                name: planCard.statusGlyph
                                                size: 15
                                                ink: planCard.accentInk
                                                filled: planCard.state === "done" || planCard.state === "failed"
                                            }

                                            Label {
                                                Layout.fillWidth: true
                                                text: planCard.p.title || root.planStateLabel(planCard.state, !!planCard.p.warn)
                                                typeRole: "detail"
                                                font.weight: Font.Medium
                                                inkRole: planCard.state === "dismissed" || planCard.state === "back" ? "fg2" : "fg"
                                                elide: Text.ElideRight
                                                maximumLineCount: planCard.isReceipt ? 1 : 2
                                                wrapMode: planCard.isReceipt ? Text.NoWrap : Text.Wrap
                                            }

                                            Label {
                                                visible: planCard.isReceipt && !planCard.detailsExpanded && planCard.summaryTag !== "" && planBody.width > 360
                                                text: planCard.summaryTag
                                                typeRole: "monoSm"
                                                inkRole: "fg3"
                                                elide: Text.ElideRight
                                                Layout.maximumWidth: 96
                                            }

                                            Label {
                                                visible: !planCard.isReceipt
                                                text: root.planStateLabel(planCard.state, !!planCard.p.warn)
                                                typeRole: "monoSm"
                                                ink: planCard.accentInk
                                            }

                                            Plaque {
                                                objectName: "ryoniPlanUndo"
                                                visible: planCard.state === "done" && !!planCard.entryRoot.itemData.undoId
                                                small: true
                                                kind: "quiet"
                                                text: Lithic.tr("Undo")
                                                onClicked: if (planCard.entryRoot.itemData.undoId) root.undoPlan(planCard.entryRoot.itemData.undoId)
                                            }
                                            Plaque {
                                                objectName: "ryoniPlanRedo"
                                                visible: planCard.state === "back" && !!planCard.p.id
                                                small: true
                                                kind: "quiet"
                                                text: Lithic.tr("Redo")
                                                onClicked: if (planCard.p.id) root.redoPlan(planCard.p.id)
                                            }

                                            Glyph {
                                                visible: planCard.isReceipt && planCard.hasDetails
                                                name: "expand_more"
                                                size: 15
                                                ink: Lithic.fg3
                                                rotation: planCard.detailsExpanded ? 180 : 0
                                                Behavior on rotation {
                                                    NumberAnimation {
                                                        duration: Lithic.duration(Lithic.style.motion.spatialFast)
                                                        easing.type: Easing.BezierSpline
                                                        easing.bezierCurve: Lithic.curveMark
                                                    }
                                                }
                                            }
                                        }
                                    }

                                    ColumnLayout {
                                        Layout.fillWidth: true
                                        visible: planCard.detailsExpanded && planCard.hasDetails
                                        spacing: LithicTokens.space.s1 + 2

                                        Rectangle {
                                            visible: planCard.isReceipt
                                            Layout.fillWidth: true
                                            height: 1
                                            color: Lithic.vein
                                        }

                                        AskPlanRows {
                                            Layout.fillWidth: true
                                            visible: (planCard.p.rows || []).length > 0 && planCard.state !== "dismissed"
                                            rows: (planCard.p.rows || []).slice(0, 8)
                                            more: Math.max(0, Number(planCard.p.total || 0) - Math.min(8, (planCard.p.rows || []).length))
                                            quiet: planCard.isReceipt
                                        }

                                        Label {
                                            Layout.fillWidth: true
                                            readonly property string noteText: planCard.state === "failed"
                                                ? (planCard.entryRoot.itemData.said || planCard.p.note || "")
                                                : (planCard.p.note || "")
                                            visible: noteText !== ""
                                            text: noteText
                                            typeRole: "detail"
                                            inkRole: planCard.state === "failed" ? "fg" : "fg2"
                                            wrapMode: Text.Wrap
                                        }
                                    }

                                    RowLayout {
                                        visible: planCard.state === "planned"
                                        Layout.fillWidth: true
                                        spacing: LithicTokens.space.s2
                                        Item { Layout.fillWidth: true }
                                        Plaque {
                                            objectName: "ryoniPlanDismiss"
                                            small: true
                                            kind: "quiet"
                                            text: Lithic.tr("Dismiss")
                                            onClicked: if (planCard.p.id) root.dismissPlan(planCard.p.id)
                                        }
                                        Plaque {
                                            objectName: "ryoniPlanApply"
                                            small: true
                                            kind: planCard.p.warn ? "danger" : "gold"
                                            text: planCard.p.yes || Lithic.tr("Apply")
                                            onClicked: if (planCard.p.id) root.applyPlan(planCard.p.id)
                                        }
                                    }
                                }
                            }
                        }

                        Component {
                            id: errorEntryComp
                            CutRect {
                                id: errorCard
                                readonly property var entryRoot: parent.entryRoot
                                width: parent.width
                                implicitHeight: errorBody.implicitHeight + 18
                                part: "card"
                                fill: Lithic.paint("card")
                                strokeWidth: 1
                                strokeColor: Lithic.alpha(Lithic.jasper, 0.55)

                                Rectangle {
                                    x: 5
                                    y: 7
                                    width: 3
                                    height: Math.max(10, parent.height - 14)
                                    radius: Lithic.style.shape === "round" ? 1.5 : 0
                                    color: Lithic.jasper
                                }

                                ColumnLayout {
                                    id: errorBody
                                    anchors.left: parent.left
                                    anchors.right: parent.right
                                    anchors.top: parent.top
                                    anchors.leftMargin: 15
                                    anchors.rightMargin: LithicTokens.space.s3
                                    anchors.topMargin: 9
                                    spacing: LithicTokens.space.s2

                                    RowLayout {
                                        Layout.fillWidth: true
                                        spacing: LithicTokens.space.s2
                                        Glyph { name: "error"; size: 15; ink: Lithic.jasper; filled: true }
                                        Label {
                                            Layout.fillWidth: true
                                            text: errorCard.entryRoot.itemData.text || ""
                                            typeRole: "detail"
                                            inkRole: "fg"
                                            wrapMode: Text.Wrap
                                        }
                                        Plaque {
                                            visible: root.lastUserPrompt !== "" && !root.busy
                                            small: true
                                            kind: "quiet"
                                            text: Lithic.tr("Retry")
                                            onClicked: root.regenerateLast()
                                        }
                                    }
                                }
                            }
                        }

                        // ── Conversation Entries (incremental ListModel + lazy kind Loader) ──
                        Repeater {
                            model: entriesModel
                            delegate: Item {
                                id: entryRoot
                                required property int index
                                required property string entryId
                                required property string kind
                                required property string payloadJson
                                required property string streamText
                                required property bool streaming
                                required property bool prevIsAction
                                required property bool nextIsAction
                                required property bool isLast
                                required property bool animate

                                readonly property var itemData: {
                                    try { return JSON.parse(payloadJson) }
                                    catch (e) { return ({ id: entryId, kind: kind }) }
                                }
                                readonly property bool isLastAssistant: kind === "assistant" && entryId !== "" && entryId === root.lastAssistantId
                                readonly property string liveText: kind === "assistant" ? root.stripSuggestionsTag(streamText) : String(itemData.text || "")
                                width: feedCol.width
                                implicitHeight: entryLoader.item && entryLoader.item.visible ? entryLoader.item.implicitHeight : 0

                                // Smooth entrance rise for newly appended entries (skipped on history load)
                                transform: Translate { id: entryShift; y: 0 }
                                Component.onCompleted: {
                                    if (!entryRoot.animate || Lithic.reduceMotion) return
                                    entryRoot.opacity = 0
                                    entryShift.y = 8
                                    entryIn.start()
                                }
                                ParallelAnimation {
                                    id: entryIn
                                    NumberAnimation {
                                        target: entryRoot; property: "opacity"; to: 1
                                        duration: Lithic.duration(180); easing.type: Easing.OutCubic
                                    }
                                    NumberAnimation {
                                        target: entryShift; property: "y"; to: 0
                                        duration: Lithic.duration(220)
                                        easing.type: Easing.BezierSpline; easing.bezierCurve: Lithic.curveMove
                                    }
                                }

                                Loader {
                                    id: entryLoader
                                    readonly property var entryRoot: entryRoot
                                    width: parent.width
                                    sourceComponent: entryRoot.kind === "user" ? userEntryComp
                                        : entryRoot.kind === "action" ? actionEntryComp
                                        : entryRoot.kind === "assistant" ? assistantEntryComp
                                        : entryRoot.kind === "show" ? showEntryComp
                                        : entryRoot.kind === "plan" ? planEntryComp
                                        : entryRoot.kind === "error" ? errorEntryComp
                                        : null
                                }
                            }
                        }

                        // ── Contextual Follow-Up Suggestions (after finished turn) ──
                        Column {
                            id: suggestionsBlock
                            objectName: "ryoniSuggestions"
                            visible: !root.busy && entriesModel.count > 0 && root.followUpSuggestions.length > 0
                            width: feedCol.width
                            topPadding: LithicTokens.space.s1
                            spacing: LithicTokens.space.s1 + 2

                            Label {
                                text: Lithic.tr("Next steps")
                                typeRole: "monoSm"
                                inkRole: "fg3"
                            }

                            Flow {
                                width: parent.width
                                spacing: 6

                                Repeater {
                                    model: root.followUpSuggestions
                                    delegate: CutRect {
                                        id: sugChip
                                        required property string modelData
                                        objectName: "ryoniSuggestionChip"
                                        readonly property bool hot: sugArea.containsMouse
                                        width: Math.min(suggestionsBlock.width, Math.ceil(sugMeasure.implicitWidth) + 38)
                                        height: 30
                                        part: "chip"
                                        fill: Lithic.stateFill(Lithic.paint("chip"), Lithic.paint("chipInk"), hot, sugArea.pressed)
                                        strokeWidth: 1
                                        strokeColor: hot ? hikari.tone.accent : Lithic.vein
                                        ChiselColorBehavior on fill { duration: Lithic.style.motion.hoverIn }
                                        ChiselColorBehavior on strokeColor { duration: Lithic.style.motion.hoverIn }

                                        Text {
                                            id: sugMeasure
                                            visible: false
                                            text: sugChip.modelData
                                            font.family: Lithic.typeStyle("detail").family
                                            font.pixelSize: Lithic.typeStyle("detail").pixelSize
                                        }

                                        RowLayout {
                                            id: sugRow
                                            anchors.verticalCenter: parent.verticalCenter
                                            anchors.left: parent.left
                                            anchors.right: parent.right
                                            anchors.leftMargin: 10
                                            anchors.rightMargin: 10
                                            spacing: 5

                                            Glyph {
                                                name: "arrow_forward"
                                                size: 13
                                                ink: sugChip.hot ? hikari.tone.accent : Lithic.fg3
                                            }
                                            Label {
                                                Layout.fillWidth: true
                                                text: sugChip.modelData
                                                typeRole: "detail"
                                                ink: sugChip.hot ? Lithic.fg : Lithic.fg2
                                                elide: Text.ElideRight
                                                maximumLineCount: 1
                                            }
                                        }

                                        MouseArea {
                                            id: sugArea
                                            anchors.fill: parent
                                            hoverEnabled: true
                                            cursorShape: Qt.PointingHandCursor
                                            onClicked: root.sendPrompt(sugChip.modelData)
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                ScrollRail {
                    id: feedRail
                    anchors.right: parent.right
                    anchors.rightMargin: 2
                    anchors.top: parent.top
                    anchors.bottom: parent.bottom
                    anchors.topMargin: LithicTokens.space.s2
                    anchors.bottomMargin: LithicTokens.space.s2
                    flickable: feed
                }

                // Floating Jump-to-latest pill when scrolled up
                Plaque {
                    anchors.horizontalCenter: parent.horizontalCenter
                    anchors.bottom: parent.bottom
                    anchors.bottomMargin: LithicTokens.space.s2
                    visible: opacity > 0.01
                    opacity: root.showJumpBottom ? 1 : 0
                    small: true
                    kind: "tonal"
                    glyph: "arrow_downward"
                    text: root.busy ? Lithic.tr("Live output") : Lithic.tr("Latest")
                    onClicked: {
                        root.stickToBottom = true
                        root.scrollToEnd(true)
                    }
                    ChiselNumberBehavior on opacity { duration: Lithic.style.motion.hoverIn }
                }

                // Dismiss backdrop when model picker is open
                MouseArea {
                    anchors.fill: parent
                    visible: root.modelsOpen && !root.historyOpen
                    z: 8
                    onClicked: root.modelsOpen = false
                }
            }

            // ── Exact Oni Helper / Ryofiles Spatial-Morph Model Picker ──
            AskUnfoldDown {
                id: modelUnfold
                objectName: "ryoniModelsUnfold"
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                anchors.leftMargin: LithicTokens.space.s3
                anchors.rightMargin: LithicTokens.space.s3
                anchors.bottomMargin: LithicTokens.space.s1
                height: modelPicker.implicitHeight
                z: 10
                edge: "top"
                part: "menu"
                open: root.modelsOpen && !root.historyOpen

                AskModelList {
                    id: modelPicker
                    bare: true
                    suppressLayer: modelUnfold.moving
                    width: modelUnfold.width
                    groups: root.modelGroups
                    loading: root.modelsLoading
                    shownOpen: root.modelsOpen && !root.historyOpen
                    maxHeight: Math.min(390, Math.max(200, modelUnfold.parent.height - 24))
                    onPick: id => root.pickModelById(id)
                    onCloseRequested: {
                        root.modelsOpen = false
                        Qt.callLater(root.focusInput)
                    }
                }
            }
        }

        // ── Animated Live Model Progress Strip (with working Ryoni mascot) ──
        AskProgressBanner {
            id: progressBanner
            objectName: "ryoniProgressBanner"
            Layout.fillWidth: true
            Layout.leftMargin: LithicTokens.space.s3
            Layout.rightMargin: LithicTokens.space.s3
            active: root.busy && !root.historyOpen
            statusText: root.liveStatusText
            activeGlyph: root.toolGlyph(root.activeToolName)
            activeTint: root.toolTint(root.activeToolName)
            stepCount: root.turnSteps.length
            writing: root.turnHasStreamText
            steps: root.turnSteps
        }

        // ── Composer Dock ──
        Item {
            Layout.fillWidth: true
            Layout.preferredHeight: composerFrame.implicitHeight + LithicTokens.space.s3 * 2
            visible: !root.historyOpen
            z: 2

            Rectangle {
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.top: parent.top
                anchors.leftMargin: LithicTokens.space.s3
                anchors.rightMargin: LithicTokens.space.s3
                height: 1
                color: hikari.tone.guide
            }

            CutRect {
                id: composerFrame
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                anchors.leftMargin: LithicTokens.space.s3
                anchors.rightMargin: LithicTokens.space.s3
                implicitHeight: composerCol.implicitHeight + LithicTokens.space.s2 * 2
                part: "card"
                fill: Lithic.paint("card")
                strokeWidth: 1
                strokeColor: inputField.activeFocus ? hikari.tone.accent : Lithic.paint("cardStroke")
                ChiselColorBehavior on strokeColor { duration: Lithic.style.motion.focusIn }

                ColumnLayout {
                    id: composerCol
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.top: parent.top
                    anchors.margins: LithicTokens.space.s2
                    spacing: LithicTokens.space.s2

                    Item {
                        Layout.fillWidth: true
                        Layout.preferredHeight: Math.min(120, Math.max(24, inputField.contentHeight))

                        Flickable {
                            id: inputFlick
                            anchors.fill: parent
                            clip: true
                            contentWidth: width
                            contentHeight: inputField.contentHeight
                            boundsBehavior: Flickable.StopAtBounds

                            TextEdit {
                                id: inputField
                                objectName: "ryoniInput"
                                width: inputFlick.width
                                height: Math.max(inputFlick.height, contentHeight)
                                wrapMode: TextEdit.Wrap
                                selectByMouse: true
                                enabled: !root.busy
                                color: Lithic.fg
                                selectionColor: Lithic.sel
                                selectedTextColor: Lithic.onSel
                                font.family: Lithic.typeStyle("body").family
                                font.pixelSize: Lithic.typeStyle("body").pixelSize
                                font.weight: Lithic.typeStyle("body").weight
                                leftPadding: 4
                                rightPadding: 4
                                topPadding: 2
                                bottomPadding: 2

                                onCursorRectangleChanged: {
                                    if (cursorRectangle.y < inputFlick.contentY)
                                        inputFlick.contentY = cursorRectangle.y
                                    else if (cursorRectangle.y + cursorRectangle.height > inputFlick.contentY + inputFlick.height)
                                        inputFlick.contentY = cursorRectangle.y + cursorRectangle.height - inputFlick.height
                                }
                                Keys.onPressed: event => {
                                    if (root.modelsOpen && modelPicker.handleKey(event)) {
                                        event.accepted = true
                                        return
                                    }
                                    if ((event.key === Qt.Key_Return || event.key === Qt.Key_Enter)
                                        && !(event.modifiers & Qt.ShiftModifier)) {
                                        event.accepted = true
                                        root.sendPrompt(text)
                                    } else if (event.key === Qt.Key_Up && text.length === 0 && root.lastUserPrompt !== "") {
                                        event.accepted = true
                                        text = root.lastUserPrompt
                                        cursorPosition = text.length
                                    } else if (event.key === Qt.Key_Escape) {
                                        if (root.modelsOpen) {
                                            root.modelsOpen = false
                                            event.accepted = true
                                        } else if (root.historyOpen) {
                                            root.historyOpen = false
                                            event.accepted = true
                                        }
                                    }
                                }
                            }
                        }

                        Label {
                            x: 4
                            y: 2
                            width: parent.width - 8
                            visible: inputField.text.length === 0 && inputField.preeditText.length === 0
                            text: root.onGamePage && root.contextLabel
                                ? Lithic.tr("Ask about %1…").arg(root.contextLabel)
                                : Lithic.tr("Ask about a game, mod, or prefix…")
                            typeRole: "body"
                            inkRole: "fg3"
                        }
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2

                        AskModelChip {
                            objectName: "ryoniModelsToggle"
                            name: root.modelLabel
                            oni: root.modelIsOni
                            letter: root.modelLabel.charAt(0).toUpperCase()
                            open: root.modelsOpen
                            room: Math.max(80, composerCol.width - 140)
                            onClicked: {
                                root.loadModels()
                                root.modelsOpen = !root.modelsOpen
                                if (root.modelsOpen) Qt.callLater(() => modelPicker.focusSearch())
                            }
                        }

                        Item { Layout.fillWidth: true }

                        Plaque {
                            objectName: "ryoniSend"
                            small: true
                            kind: root.busy ? "dangerLine"
                                : inputField.text.trim().length > 0 ? "gold"
                                : "quiet"
                            glyph: root.busy ? "stop" : "arrow_upward"
                            text: root.busy ? Lithic.tr("Stop") : Lithic.tr("Send")
                            enabled: root.busy || inputField.text.trim().length > 0
                            onClicked: root.busy ? root.cancelTurn() : root.sendPrompt(inputField.text)
                        }
                    }
                }
            }
        }
    }
}

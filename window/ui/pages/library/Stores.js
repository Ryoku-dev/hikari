.pragma library

// display names for known stores; unknown ones fall back to upper-cased id
const names = {
    hubcap: "Hubcap+ SteaMoon"
}

function label(store) {
    const key = String(store || "").toLowerCase()
    if (!key) return ""
    return names[key] || key.toUpperCase()
}

#include <QClipboard>
#include <QFileInfo>
#include <QFileSystemWatcher>
#include <QGuiApplication>
#include <QIcon>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQmlApplicationEngine>
#include <QQmlContext>
#include <QQuickWindow>
#include <QSurfaceFormat>
#include <QStandardPaths>
#include <QTimer>
#include <cstdlib>
#include <mutex>

extern "C" void goStartup();
extern "C" void goCall(int, char *, char *, int);
extern "C" char *goSay(char *);

class Bridge : public QObject {
    Q_OBJECT
    Q_PROPERTY(bool showGloss READ showGloss NOTIFY appearanceChanged)
public:
    QQuickWindow *window = nullptr;
    bool showGloss() const {
        QFile shell(QStandardPaths::writableLocation(QStandardPaths::GenericConfigLocation) + "/ryoku/shell.json");
        if (!shell.open(QFile::ReadOnly))
            return true;
        return QJsonDocument::fromJson(shell.readAll()).object().value("showJapaneseGloss").toBool(true);
    }

    // timeoutMs raises the reply deadline for calls that wait for a person
    // (a browser login); 0 keeps the client default.
    Q_INVOKABLE void call(int id, const QString &method, const QString &params, int timeoutMs) {
        goCall(id, method.toUtf8().data(), params.toUtf8().data(), timeoutMs);
    }
    Q_INVOKABLE QString say(const QString &text) {
        char *said = goSay(text.toUtf8().data());
        const auto result = QString::fromUtf8(said);
        free(said);
        return result;
    }
    Q_INVOKABLE void copy(const QString &text) {
        QGuiApplication::clipboard()->setText(text);
    }
    Q_INVOKABLE QString localPath(const QUrl &url) {
        return url.toLocalFile();
    }
signals:
    void response(int id, const QString &data, const QString &problem);
    void daemonEvent(const QString &name, const QString &data);
    void activateRequested(const QString &page, const QString &link);
    void appearanceChanged();
};

// Go workers may finish during shutdown. Queue copies on the UI thread,
// letting Qt discard undelivered calls when their receiver is destroyed.
static std::mutex receiverLock;
static Bridge *receiver = nullptr;

extern "C" void postReply(int id, char *json, char *error) {
    std::lock_guard lock(receiverLock);
    if (auto *target = receiver) {
        QMetaObject::invokeMethod(target, [target, id, data = QString::fromUtf8(json),
                                           message = QString::fromUtf8(error)] {
            emit target->response(id, data, message);
        }, Qt::QueuedConnection);
    }
}

extern "C" void postEvent(char *name, char *json) {
    std::lock_guard lock(receiverLock);
    if (auto *target = receiver) {
        QMetaObject::invokeMethod(target, [target, key = QString::fromUtf8(name),
                                           data = QString::fromUtf8(json)] {
            emit target->daemonEvent(key, data);
        }, Qt::QueuedConnection);
    }
}

extern "C" void postActivate(char *page, char *link) {
    std::lock_guard lock(receiverLock);
    if (auto *target = receiver) {
        QMetaObject::invokeMethod(target, [target, p = QString::fromUtf8(page),
                                           l = QString::fromUtf8(link)] {
            if (target->window) {
                target->window->show();
                target->window->raise();
                target->window->requestActivate();
            }
            emit target->activateRequested(p, l);
        }, Qt::QueuedConnection);
    }
}

extern "C" int runQt(char *initialPage, char *initialLink, char *translations) {
    int argc = 1;
    char name[] = "hikari-ui";
    char *argv[] = {name, nullptr};
    qputenv("QML_XHR_ALLOW_FILE_READ", "1"); // Lithic reads local Ryoku preferences.
    // Without a depth, Qt can take a 16-bit surface, which tints and bands close tones.
    auto format = QSurfaceFormat::defaultFormat();
    format.setRedBufferSize(8);
    format.setGreenBufferSize(8);
    format.setBlueBufferSize(8);
    QSurfaceFormat::setDefaultFormat(format);
    QGuiApplication app(argc, argv);
    app.setApplicationDisplayName("Hikari");
    app.setDesktopFileName("hikari");
    app.setWindowIcon(QIcon::fromTheme("hikari", QIcon(":/appicon.png")));

    const auto page = QString::fromUtf8(initialPage);
    const auto link = QString::fromUtf8(initialLink);
    Bridge bridge;

    // Do not force the software renderer: its Shape path paints unclipped
    // over the page header once a row scrolls out of a clipped Flickable
    // (ryomanager issue #8). QT_QUICK_BACKEND=software remains the opt-in.

    QFileSystemWatcher watcher;
    QTimer debounce;
    debounce.setSingleShot(true);
    const auto config = QStandardPaths::writableLocation(QStandardPaths::GenericConfigLocation) + "/ryoku";
    const auto cache = QStandardPaths::writableLocation(QStandardPaths::GenericCacheLocation) + "/ryoku";
    const QStringList watched{config, cache, config + "/shell.json", config + "/theme.json",
                              config + "/matugen.json", cache + "/colors.json"};
    auto watch = [&] {
        for (const auto &file : watched)
            if (QFileInfo::exists(file) && !watcher.files().contains(file) && !watcher.directories().contains(file))
                watcher.addPath(file);
    };
    watch();
    QObject::connect(&watcher, &QFileSystemWatcher::directoryChanged, [&] { debounce.start(200); });
    QObject::connect(&watcher, &QFileSystemWatcher::fileChanged, [&] { debounce.start(200); });
    QObject::connect(&debounce, &QTimer::timeout, [&] {
        watch();
        emit bridge.appearanceChanged();
    });

    {
        std::lock_guard lock(receiverLock);
        receiver = &bridge;
    }
    goStartup();
    QQmlApplicationEngine engine;
    engine.addImportPath("qrc:/vendor/qml");
    engine.rootContext()->setContextProperty("nativeBridge", &bridge);
    engine.rootContext()->setContextProperty("initialPage", page);
    engine.rootContext()->setContextProperty("initialLink", link);
    engine.rootContext()->setContextProperty("translations", QString::fromUtf8(translations));
    engine.load(QUrl("qrc:/Main.qml"));
    if (!engine.rootObjects().isEmpty())
        bridge.window = qobject_cast<QQuickWindow *>(engine.rootObjects().first());
    const int status = bridge.window ? app.exec() : 1;
    std::lock_guard lock(receiverLock);
    receiver = nullptr;
    return status;
}

#include "bridge_generated.moc"
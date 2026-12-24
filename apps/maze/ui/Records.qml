// Records: every maze that was finished, with how often and the best time,
// signed in handwriting. Tap a maze to see all its times and play it again.
import QtQuick
import "ink"
import "MazeGen.js" as MazeGen

Rectangle {
    id: page
    color: "white"

    property var levels: []
    property var mazes: ({})        // key -> { lv, n, plays, times: [{ms, at}], best, sig }
    property int rev: 0             // bumped by main.qml whenever mazes change
    property string selected: ""    // key of the maze being shown, "" for the table

    signal back
    signal play(int level, int number)

    readonly property var rows: {
        rev;
        const out = [];
        for (const k in mazes) out.push(Object.assign({ key: k }, mazes[k]));
        out.sort((a, b) => a.lv - b.lv || a.n - b.n);
        return out;
    }
    readonly property var current: { rev; return selected !== "" ? mazes[selected] : null; }

    function title(r) { return levels[r.lv].name + " maze " + r.n; }

    // Swallow taps, so nothing reaches the board underneath.
    MouseArea { anchors.fill: parent }

    // ---- header ---------------------------------------------------------------
    Item {
        id: header
        anchors.top: parent.top
        anchors.topMargin: 30
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: 60
        anchors.rightMargin: 60
        height: 120
        Text {
            anchors.verticalCenter: parent.verticalCenter
            text: page.current ? page.title(page.current) : "Records"
            font.pixelSize: 80
            font.bold: true
        }
        BigButton {
            anchors.right: parent.right
            width: 220
            label: "Back"
            onTapped: page.selected !== "" ? page.selected = "" : page.back()
        }
    }

    // ---- the table ------------------------------------------------------------
    Item {
        id: table
        visible: page.selected === ""
        anchors.top: header.bottom
        anchors.topMargin: 40
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.leftMargin: 60
        anchors.rightMargin: 60
        anchors.bottomMargin: 40

        readonly property var colX: [0, 520, 760, 1000]   // Maze, Played, Best, Name

        Item {
            id: tableHead
            width: parent.width
            height: 80
            Repeater {
                model: ["Maze", "Played", "Best", "Name"]
                Text {
                    x: table.colX[index]
                    anchors.verticalCenter: parent.verticalCenter
                    text: modelData
                    font.pixelSize: 40
                    font.bold: true
                }
            }
            Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 5; color: "black" }
        }

        Text {
            visible: page.rows.length === 0
            anchors.top: tableHead.bottom
            anchors.topMargin: 120
            anchors.horizontalCenter: parent.horizontalCenter
            horizontalAlignment: Text.AlignHCenter
            text: "No mazes finished yet.\nDraw a line to the star and\nyour time will be here!"
            font.pixelSize: 48
            lineHeight: 1.3
        }

        ListView {
            id: list
            objectName: "recordsList"
            anchors.top: tableHead.bottom
            anchors.bottom: parent.bottom
            width: parent.width
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            model: page.rows
            delegate: Item {
                id: row
                objectName: "recordRow" + index
                required property var modelData
                required property int index
                width: list.width
                height: 130
                Text {
                    x: table.colX[0]
                    anchors.verticalCenter: parent.verticalCenter
                    text: page.title(row.modelData)
                    font.pixelSize: 44
                    font.bold: true
                }
                Text {
                    x: table.colX[1] + 40
                    anchors.verticalCenter: parent.verticalCenter
                    text: row.modelData.plays
                    font.pixelSize: 44
                }
                Text {
                    x: table.colX[2]
                    anchors.verticalCenter: parent.verticalCenter
                    text: MazeGen.formatTime(row.modelData.best)
                    font.pixelSize: 44
                }
                SignatureView {
                    x: table.colX[3]
                    width: row.width - x - 10
                    height: row.height - 16
                    anchors.verticalCenter: parent.verticalCenter
                    sig: row.modelData.sig || null
                    lineWidth: 4
                }
                Text {
                    visible: !row.modelData.sig
                    x: table.colX[3] + 40
                    anchors.verticalCenter: parent.verticalCenter
                    text: "-"
                    font.pixelSize: 44
                }
                Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 2; color: "#909090" }
                TapArea { anchors.fill: parent; onTapped: page.selected = row.modelData.key }
            }
        }
    }

    // ---- one maze -------------------------------------------------------------
    Item {
        id: detail
        visible: page.current !== null
        anchors.top: header.bottom
        anchors.topMargin: 40
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.leftMargin: 60
        anchors.rightMargin: 60
        anchors.bottomMargin: 40

        Column {
            id: best
            width: parent.width
            spacing: 20
            Text {
                text: page.current ? "Best time  " + MazeGen.formatTime(page.current.best) : ""
                font.pixelSize: 60
                font.bold: true
            }
            Rectangle {
                width: parent.width
                height: 260
                radius: 12
                border.width: 4
                border.color: "black"
                visible: page.current && page.current.sig ? true : false
                SignatureView {
                    anchors.fill: parent
                    anchors.margins: 10
                    sig: page.current ? page.current.sig || null : null
                    lineWidth: 6
                }
            }
            Text {
                text: page.current ? "Played " + page.current.plays + (page.current.plays === 1 ? " time" : " times") : ""
                font.pixelSize: 44
            }
            BigButton {
                objectName: "playThis"
                width: 520
                label: "Play this maze"
                onTapped: {
                    const c = page.current;
                    page.selected = "";
                    page.play(c.lv, c.n);
                }
            }
            Rectangle { width: parent.width; height: 5; color: "black" }
        }

        ListView {
            id: times
            anchors.top: best.bottom
            anchors.topMargin: 10
            anchors.bottom: parent.bottom
            width: parent.width
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            // Latest first.
            model: page.current ? page.current.times.slice().reverse() : []
            delegate: Item {
                id: trow
                required property var modelData
                required property int index
                width: times.width
                height: 90
                readonly property bool isBest: page.current && modelData.ms === page.current.best
                Text {
                    x: 0
                    anchors.verticalCenter: parent.verticalCenter
                    text: MazeGen.formatTime(trow.modelData.ms)
                    font.pixelSize: 48
                    font.bold: trow.isBest
                }
                Text {
                    x: 220
                    anchors.verticalCenter: parent.verticalCenter
                    text: trow.isBest ? "best!" : ""
                    font.pixelSize: 40
                    font.bold: true
                }
                Text {
                    anchors.right: parent.right
                    anchors.verticalCenter: parent.verticalCenter
                    text: trow.modelData.at ? Qt.formatDateTime(new Date(trow.modelData.at), "d MMM, h:mm ap") : ""
                    font.pixelSize: 36
                    color: "#404040"
                }
                Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 2; color: "#c0c0c0" }
            }
        }
    }
}

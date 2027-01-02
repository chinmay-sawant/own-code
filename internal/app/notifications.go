package app

import (
	"context"
	"sort"
	"time"
)

const notificationHistoryLimit = 30

type notificationRecord struct {
	Kind    string
	Title   string
	Message string
	At      time.Time
}

type activityTask struct {
	activityTaskRow
	started time.Time
	cancel  context.CancelFunc
}

type activityEvent struct {
	id      int
	done    int
	total   int
	message string
}

func (a *App) notificationCenterView() notificationCenterView {
	v := notificationCenterView{
		Open:  a.notificationOpen,
		Count: len(a.notificationHistory) + len(a.activityTasks),
	}
	v.Reminder = a.reviewReminderViewState()
	if v.Reminder.Show {
		v.Count++
	}

	ids := make([]int, 0, len(a.activityTasks))
	for id := range a.activityTasks {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	if len(ids) > 3 {
		ids = ids[len(ids)-3:]
	}
	for _, id := range ids {
		task := a.activityTasks[id]
		if task == nil {
			continue
		}
		row := task.activityTaskRow
		row.HasProgress = row.Total > 0
		if row.HasProgress {
			row.Percent = min(100, max(0, row.Done*100/row.Total))
		}
		v.Tasks = append(v.Tasks, row)
	}

	start := max(0, len(a.notificationHistory)-6)
	for i := len(a.notificationHistory) - 1; i >= start; i-- {
		n := a.notificationHistory[i]
		v.Recent = append(v.Recent, notificationRow{
			Kind:    n.Kind,
			Title:   n.Title,
			Message: n.Message,
			When:    n.At.Format("15:04"),
		})
	}

	return v
}

func (a *App) recordNotification(kind, title, message string) {
	title, message = shortPath(title), shortPath(message)
	a.notificationHistory = append(a.notificationHistory, notificationRecord{
		Kind: kind, Title: title, Message: message, At: time.Now(),
	})
	if len(a.notificationHistory) > notificationHistoryLimit {
		copy(a.notificationHistory, a.notificationHistory[len(a.notificationHistory)-notificationHistoryLimit:])
		a.notificationHistory = a.notificationHistory[:notificationHistoryLimit]
	}
}

func (a *App) toggleNotificationCenter() {
	a.notificationOpen = !a.notificationOpen
	a.refresh()
}

func (a *App) closeNotificationCenter() {
	if !a.notificationOpen {
		return
	}
	a.notificationOpen = false
	a.refresh()
}

func (a *App) clearNotificationHistory() {
	a.notificationHistory = nil
	a.refresh()
}

func (a *App) startActivityTask(title, message string, cancel context.CancelFunc) int {
	a.activityTaskSeq++
	if a.activityTasks == nil {
		a.activityTasks = make(map[int]*activityTask)
	}
	a.activityTasks[a.activityTaskSeq] = &activityTask{
		activityTaskRow: activityTaskRow{
			ID: a.activityTaskSeq, Title: title, Message: message,
			Cancellable: cancel != nil,
		},
		started: time.Now(),
		cancel:  cancel,
	}
	a.refresh()
	return a.activityTaskSeq
}

// publishActivityProgress may be called by a worker. Events are coalescible:
// the next progress value is more useful than an old value if the page is busy.
func (a *App) publishActivityProgress(id, done, total int, message string) {
	if a.activityEvents == nil {
		return
	}
	event := activityEvent{id: id, done: done, total: total, message: message}
	select {
	case a.activityEvents <- event:
	default:
		select {
		case <-a.activityEvents:
		default:
		}
		select {
		case a.activityEvents <- event:
		default:
		}
	}
	if a.page != nil {
		a.page.WantFrameIn(0)
	}
}

func (a *App) receiveActivityEvents(ctx context.Context) bool {
	changed := false
	for {
		select {
		case event := <-a.activityEvents:
			task := a.activityTasks[event.id]
			if task == nil {
				continue
			}
			task.Done = max(0, event.done)
			task.Total = max(0, event.total)
			if event.message != "" {
				task.Message = event.message
			}
			if event.id == a.searchTaskID {
				a.searchProgressDone = max(0, event.done)
				a.searchProgressTotal = max(0, event.total)
			}
			if event.id == a.replaceTaskID && a.replaceApplying {
				a.replaceProgressDone = max(0, event.done)
				a.replaceProgressTotal = max(0, event.total)
			}
			changed = true
		default:
			if changed {
				a.refresh()
				if a.page != nil {
					_ = a.page.Redraw(ctx)
				}
			}
			return changed
		}
	}
}

func (a *App) finishActivityTask(id int, result string) {
	task := a.activityTasks[id]
	if task == nil {
		return
	}
	delete(a.activityTasks, id)
	if time.Since(task.started) >= 500*time.Millisecond {
		a.recordNotification("info", task.Title, result)
	}
	a.refresh()
}

func (a *App) removeActivityTask(id int) {
	if a.discardActivityTask(id) {
		a.refresh()
	}
}

func (a *App) discardActivityTask(id int) bool {
	if _, ok := a.activityTasks[id]; !ok {
		return false
	}
	delete(a.activityTasks, id)

	return true
}

func (a *App) cancelActivityTask(id int) {
	task := a.activityTasks[id]
	if task == nil || task.cancel == nil || task.Stopping {
		return
	}
	task.cancel()
	task.Stopping = true
	task.Cancellable = false
	task.Message = "Stopping…"
	if task.Title == "Workspace replace" {
		task.Message = "Finishing this file…"
	}
	a.refresh()
}

func (a *App) cancelAllActivityTasks() {
	for id, task := range a.activityTasks {
		if task != nil && task.cancel != nil {
			task.cancel()
		}
		delete(a.activityTasks, id)
	}
}

package lock

import (
	"fmt"
	"sync"
	"testing"
)

func TestLocal_GetLock(t *testing.T) {
	l := NewLocal()
	var wg sync.WaitGroup
	locks := make([]*sync.Mutex, 3)
	count := 0
	for i := range locks {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			locks[i] = l.GetLock("key")
			locks[i].Lock()
			count++
			locks[i].Unlock()
		}(i)
	}
	wg.Wait()
	if count != 3 || locks[0] != locks[1] || locks[1] != locks[2] {
		t.Fatalf("locks did not serialize increments: %d", count)
	}
}

func TestLocal_Lock(t *testing.T) {
	l := NewLocal()
	wg := sync.WaitGroup{}
	m := 10
	wg.Add(m)
	i := 0
	for j := 0; j < m; j++ {
		go func() {
			l.Lock("key")
			//fmt.Println(j, i)
			i++
			fmt.Println(j, i)
			l.UnLock("key")
			wg.Done()
		}()
	}

	wg.Wait()
	if i != m {
		t.Fatalf("count = %d, want %d", i, m)
	}

}
func TestSyncMap(t *testing.T) {
	m := sync.Map{}
	wg := sync.WaitGroup{}
	wg.Add(3)
	go func() {
		v, ok := m.LoadOrStore("key", 1)
		fmt.Println(1, v, ok)
		wg.Done()
	}()
	go func() {
		v, ok := m.LoadOrStore("key", 2)
		fmt.Println(2, v, ok)
		wg.Done()
	}()
	go func() {
		v, ok := m.LoadOrStore("key", 3)
		fmt.Println(3, v, ok)
		wg.Done()
	}()
	wg.Wait()
}

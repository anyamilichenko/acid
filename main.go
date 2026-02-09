package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"

	_ "github.com/lib/pq"
)

type Bank struct {
	db *sql.DB
}

func NewBank() (*Bank, error) {
	connStr := "host=localhost port=5432 user=acid_user password=acid_password dbname=acid_demo sslmode=disable"
	db, err := sql.Open("postgres", connStr)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		return nil, err
	}

	_, err = db.Exec("SET DEFAULT_TRANSACTION_ISOLATION TO 'READ COMMITTED'")
	if err != nil {
		log.Printf("Не удалось установить уровень изоляции: %v", err)
	}

	return &Bank{db: db}, nil
}

func (b *Bank) Close() {
	b.db.Close()
}

func (b *Bank) CreateAccount(name string, initialBalance float64) (int64, error) {
	var id int64
	err := b.db.QueryRow(
		"INSERT INTO accounts (name, balance) VALUES ($1, $2) RETURNING id",
		name, initialBalance,
	).Scan(&id)
	return id, err
}

func (b *Bank) GetBalance(accountID int64) (float64, error) {
	var balance float64
	err := b.db.QueryRow(
		"SELECT balance FROM accounts WHERE id = $1",
		accountID,
	).Scan(&balance)
	return balance, err
}

func (b *Bank) GetTotalBalance() (float64, error) {
	var total float64
	err := b.db.QueryRow("SELECT COALESCE(SUM(balance), 0) FROM accounts").Scan(&total)
	return total, err
}

func (b *Bank) TransferMoney(fromID, toID int64, amount float64) error {
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}

	defer func() {
		if err != nil {
			tx.Rollback()
		}
	}()

	// ATOMICITY (Атомарность)

	// CONSISTENCY (Согласованность)
	// Проверяем, что отправитель существует
	var fromBalance float64
	err = tx.QueryRow(
		"SELECT balance FROM accounts WHERE id = $1 FOR UPDATE",
		fromID,
	).Scan(&fromBalance)
	if err != nil {
		return fmt.Errorf("отправитель не найден: %v", err)
	}

	// Проверяем, что получатель существует
	var toName string
	err = tx.QueryRow(
		"SELECT name FROM accounts WHERE id = $1",
		toID,
	).Scan(&toName)
	if err != nil {
		return fmt.Errorf("получатель не найден: %v", err)
	}

	// Проверяем, что это не перевод самому себе
	if fromID == toID {
		return fmt.Errorf("нельзя переводить самому себе")
	}

	// Проверяем достаточность средств
	if fromBalance < amount {
		return fmt.Errorf("недостаточно средств: %.2f < %.2f", fromBalance, amount)
	}

	// Проверяем положительность суммы
	if amount <= 0 {
		return fmt.Errorf("сумма перевода должна быть положительной")
	}

	// Списываем средства
	_, err = tx.Exec(
		"UPDATE accounts SET balance = balance - $1 WHERE id = $2",
		amount, fromID,
	)
	if err != nil {
		return fmt.Errorf("ошибка списания: %v", err)
	}

	// Зачисляем средства
	_, err = tx.Exec(
		"UPDATE accounts SET balance = balance + $1 WHERE id = $2",
		amount, toID,
	)
	if err != nil {
		return fmt.Errorf("ошибка зачисления: %v", err)
	}

	_, err = tx.Exec(
		"INSERT INTO transactions (from_account, to_account, amount, status) VALUES ($1, $2, $3, $4)",
		fromID, toID, amount, "SUCCESS",
	)
	if err != nil {
		return fmt.Errorf("ошибка записи транзакции: %v", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("ошибка коммита: %v", err)
	}

	log.Printf("✓ Перевод %.2f с %d на %d выполнен успешно", amount, fromID, toID)
	return nil
}

// демонстрация атомарности
func (b *Bank) DemonstrateAtomicity() {
	fmt.Println("\nAtomicity")
	fmt.Println("Транзакция выполняется полностью или не выполняется вовсе")

	aliceID, err := b.CreateAccount("Алиса", 1000.00)
	if err != nil {
		log.Printf("Ошибка создания счета: %v", err)
		return
	}

	bobID, err := b.CreateAccount("Боб", 500.00)
	if err != nil {
		log.Printf("Ошибка создания счета: %v", err)
		return
	}

	fmt.Println("\nПример 1: Успешный перевод")
	fmt.Printf("До перевода: Алиса = 1000.00, Боб = 500.00\n")

	err = b.TransferMoney(aliceID, bobID, 200.00)
	if err != nil {
		fmt.Printf("Ошибка: %v\n", err)
	} else {
		aliceBalance, _ := b.GetBalance(aliceID)
		bobBalance, _ := b.GetBalance(bobID)
		fmt.Printf("После перевода: Алиса = %.2f, Боб = %.2f\n", aliceBalance, bobBalance)
	}

	fmt.Println("\nПример 2: Неуспешный перевод (недостаточно средств)")
	charlieID, err := b.CreateAccount("Чарли", 200.00)
	if err != nil {
		log.Printf("Ошибка создания счета: %v", err)
		return
	}

	aliceBalance, _ := b.GetBalance(aliceID)
	fmt.Printf("До попытки перевода: Чарли = 200.00, Алиса = %.2f\n", aliceBalance)

	err = b.TransferMoney(charlieID, aliceID, 300.00)
	if err != nil {
		fmt.Printf("Ошибка (ожидаемо): %v\n", err)
	}
	charlieBalance, _ := b.GetBalance(charlieID)
	fmt.Printf("После попытки: Чарли = %.2f (баланс не изменился!)\n", charlieBalance)
}

// демонстрация согласованности
func (b *Bank) DemonstrateConsistency() {
	fmt.Println("\n\nConsistency")
	fmt.Println("База данных всегда переходит из одного согласованного состояния в другое")

	fmt.Println("\nПроверка сохранения общей суммы денег в системе:")

	initialTotal, err := b.GetTotalBalance()
	if err != nil {
		log.Printf("Ошибка получения общего баланса: %v", err)
		return
	}

	fmt.Printf("Общая сумма до операций: %.2f\n", initialTotal)

	davidID, _ := b.CreateAccount("Давид", 300.00)
	evaID, _ := b.CreateAccount("Ева", 400.00)

	b.TransferMoney(davidID, evaID, 100.00)
	b.TransferMoney(evaID, davidID, 50.00)
	b.TransferMoney(davidID, evaID, 30.00)

	finalTotal, err := b.GetTotalBalance()
	if err != nil {
		log.Printf("Ошибка получения общего баланса: %v", err)
		return
	}

	fmt.Printf("Общая сумма после операций: %.2f\n", finalTotal)
	fmt.Printf("Суммы совпадают: %v (разница = %.2f)\n",
		initialTotal+300+400 == finalTotal,
		finalTotal-(initialTotal+300+400))

	fmt.Println("\nПроверка ограничений базы данных:")

	// Попытка создать счет с отрицательным балансом
	_, err = b.db.Exec("INSERT INTO accounts (name, balance) VALUES ('Нарушитель', -100)")
	if err != nil {
		fmt.Printf("✓ CHECK constraint предотвратил отрицательный баланс: %v\n", err)
	}

	// Попытка выполнить перевод с отрицательной суммой
	err = b.TransferMoney(davidID, evaID, -50.00)
	if err != nil {
		fmt.Printf("Проверка предотвратила перевод отрицательной суммы: %v\n", err)
	}
}

// демонстрация изолированности
func (b *Bank) DemonstrateIsolation() {
	fmt.Println("\n\nIsolation")
	fmt.Println("Параллельные транзакции не мешают друг другу")

	isoID, err := b.CreateAccount("ИзоляцияТест", 1000.00)
	if err != nil {
		log.Printf("Ошибка создания счета: %v", err)
		return
	}

	// Неповторяющееся чтение

	balanceChan := make(chan float64, 2)
	doneChan := make(chan bool)

	// Транзакция 1: Читает баланс, ждет, читает снова
	go func() {
		tx, err := b.db.Begin()
		if err != nil {
			log.Printf("Ошибка начала транзакции: %v", err)
			return
		}
		defer tx.Rollback()

		// Устанавливаем уровень изоляции
		_, err = tx.Exec("SET TRANSACTION ISOLATION LEVEL READ COMMITTED")
		if err != nil {
			log.Printf("Ошибка установки уровня изоляции: %v", err)
			return
		}

		var balance1 float64
		err = tx.QueryRow("SELECT balance FROM accounts WHERE id = $1", isoID).Scan(&balance1)
		if err != nil {
			log.Printf("Ошибка чтения баланса: %v", err)
			return
		}

		balanceChan <- balance1
		fmt.Printf("Транзакция 1 (READ COMMITTED): первое чтение = %.2f\n", balance1)

		// Ждем, пока другая транзакция изменит баланс
		time.Sleep(2 * time.Second)

		var balance2 float64
		err = tx.QueryRow("SELECT balance FROM accounts WHERE id = $1", isoID).Scan(&balance2)
		if err != nil {
			log.Printf("Ошибка чтения баланса: %v", err)
			return
		}

		balanceChan <- balance2
		fmt.Printf("Транзакция 1 (READ COMMITTED): второе чтение = %.2f\n", balance2)
		fmt.Printf("Разница между чтениями: %.2f\n", balance2-balance1)

		doneChan <- true
	}()

	// Транзакция 2: Изменяет баланс
	go func() {
		time.Sleep(1 * time.Second) // Даем время первой транзакции начать чтение

		tx, err := b.db.Begin()
		if err != nil {
			log.Printf("Ошибка начала транзакции: %v", err)
			return
		}
		defer tx.Rollback()

		_, err = tx.Exec("UPDATE accounts SET balance = balance + 200 WHERE id = $1", isoID)
		if err != nil {
			log.Printf("Ошибка обновления: %v", err)
			return
		}

		err = tx.Commit()
		if err != nil {
			log.Printf("Ошибка коммита: %v", err)
			return
		}

		fmt.Printf("Транзакция 2: увеличила баланс на 200\n")
	}()

	time.Sleep(3 * time.Second)

	// REPEATABLE READ

	go func() {
		tx, err := b.db.Begin()
		if err != nil {
			log.Printf("Ошибка начала транзакции: %v", err)
			return
		}
		defer tx.Rollback()

		// Устанавливаем более строгий уровень изоляции
		_, err = tx.Exec("SET TRANSACTION ISOLATION LEVEL REPEATABLE READ")
		if err != nil {
			log.Printf("Ошибка установки уровня изоляции: %v", err)
			return
		}

		var balance1 float64
		err = tx.QueryRow("SELECT balance FROM accounts WHERE id = $1", isoID).Scan(&balance1)
		if err != nil {
			log.Printf("Ошибка чтения баланса: %v", err)
			return
		}

		fmt.Printf("Транзакция 3 (REPEATABLE READ): первое чтение = %.2f\n", balance1)

		// Другая транзакция пытается изменить данные
		go func() {
			tx2, _ := b.db.Begin()
			tx2.Exec("UPDATE accounts SET balance = balance + 100 WHERE id = $1", isoID)
			tx2.Commit()
			fmt.Printf("Транзакция 4: попытка увеличения баланса на 100\n")
		}()

		time.Sleep(1 * time.Second)

		var balance2 float64
		err = tx.QueryRow("SELECT balance FROM accounts WHERE id = $1", isoID).Scan(&balance2)
		if err != nil {
			log.Printf("Ошибка чтения баланса: %v", err)
			return
		}

		fmt.Printf("Транзакция 3 (REPEATABLE READ): второе чтение = %.2f\n", balance2)
		fmt.Printf("REPEATABLE READ гарантирует одинаковые значения: %v\n", balance1 == balance2)

		// Попытка обновить данные
		_, err = tx.Exec("UPDATE accounts SET balance = balance - 50 WHERE id = $1", isoID)
		if err != nil {
			fmt.Printf("При REPEATABLE READ обновление может привести к ошибке сериализации: %v\n", err)
		}

		doneChan <- true
	}()

	time.Sleep(3 * time.Second)
}

// демонстрация долговечности
func (b *Bank) DemonstrateDurability() {
	fmt.Println("\n\nDurability")
	fmt.Println("После фиксации транзакции изменения сохраняются навсегда")

	importantID, err := b.CreateAccount("ВажныйСчет", 10000.00)
	if err != nil {
		log.Printf("Ошибка создания счета: %v", err)
		return
	}

	fmt.Println("\nСимуляция важной банковской операции:")
	fmt.Println("1. Начинаем транзакцию")
	fmt.Println("2. Проверяем данные")
	fmt.Println("3. Выполняем операцию")
	fmt.Println("4. Фиксируем транзакцию")

	err = b.TransferMoney(importantID, 1, 5000.00)
	if err != nil {
		fmt.Printf("Ошибка при выполнении операции: %v\n", err)
		return
	}

	// Проверяем, что данные сохранились
	balance, err := b.GetBalance(importantID)
	if err != nil {
		log.Printf("Ошибка проверки баланса: %v", err)
		return
	}

	fmt.Printf("\nТекущий баланс счета %d: %.2f\n", importantID, balance)
	fmt.Println("Даже при внезапном отключении питания эти данные сохранятся.")
}

func main() {

	time.Sleep(2 * time.Second)

	bank, err := NewBank()
	if err != nil {
		log.Fatal("Ошибка подключения к PostgreSQL:", err)
	}
	defer bank.Close()

	bank.DemonstrateAtomicity()
	time.Sleep(1 * time.Second)

	bank.DemonstrateConsistency()
	time.Sleep(1 * time.Second)

	bank.DemonstrateIsolation()
	time.Sleep(1 * time.Second)

	bank.DemonstrateDurability()
	time.Sleep(1 * time.Second)

}

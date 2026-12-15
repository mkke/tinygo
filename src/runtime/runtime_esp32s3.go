//go:build esp32s3

package runtime

import (
	"device"
	"device/esp"
	"device/xtensa"
	"machine"
	"runtime/interrupt"
	"runtime/volatile"
	"unsafe"
)

// TIMG0 counts at 40MHz. The 80MHz APB clock is divided by 2.
const (
	timerDivider = 2
	nsPerTick    = 25
	timerConfig  = esp.TIMG_TCONFIG_EN | esp.TIMG_TCONFIG_INCREASE | timerDivider<<esp.TIMG_TCONFIG_DIVIDER_Pos
)

const numCPU = 2

// This is the function called on startup after the flash (IROM/DROM) is
// initialized and the stack pointer has been set.
//
//export main
func main() {
	// This initialization configures the following things:
	// * It disables all watchdog timers. They might be useful at some point in
	//   the future, but will need integration into the scheduler. For now,
	//   they're all disabled.
	// * It sets the CPU frequency to 240MHz, which is the maximum speed allowed
	//   for this CPU. Lower frequencies might be possible in the future, but
	//   running fast and sleeping quickly is often also a good strategy to save
	//   power.
	// TODO: protect certain memory regions, especially the area below the stack
	// to protect against stack overflows. See
	// esp_cpu_configure_region_protection in ESP-IDF.

	// Disable RTC watchdog.
	esp.RTC_CNTL.WDTWPROTECT.Set(0x50D83AA1)
	esp.RTC_CNTL.WDTCONFIG0.Set(0)
	esp.RTC_CNTL.WDTWPROTECT.Set(0x0) // Re-enable write protect

	// Disable Timer Group 1 watchdog.
	esp.TIMG1.WDTWPROTECT.Set(0x50D83AA1) // write protect
	esp.TIMG1.WDTCONFIG0.Set(0)           // disable TG1 WDT
	esp.TIMG1.WDTWPROTECT.Set(0x0)        // Re-enable write protect

	// Disable Timer Group 0 watchdog.
	esp.TIMG0.WDTWPROTECT.Set(0x50D83AA1) // write protect
	esp.TIMG0.WDTCONFIG0.Set(0)           // disable TG0 WDT
	esp.TIMG0.WDTWPROTECT.Set(0x0)        // Re-enable write protect

	// Disable super watchdog.
	esp.RTC_CNTL.SWD_WPROTECT.Set(0x8F1D312A)
	esp.RTC_CNTL.SWD_CONF.Set(esp.RTC_CNTL_SWD_CONF_SWD_DISABLE)
	esp.RTC_CNTL.SWD_WPROTECT.Set(0x0) // Re-enable write protect

	// Change CPU frequency from 20MHz to 80MHz, by switching from the XTAL to the
	// PLL clock source (see table "CPU Clock Frequency" in the reference manual).
	esp.SYSTEM.SetSYSCLK_CONF_SOC_CLK_SEL(1)

	// Change CPU frequency from 80MHz to 240MHz by setting SYSTEM_PLL_FREQ_SEL to
	// 1 and SYSTEM_CPUPERIOD_SEL to 2 (see table "CPU Clock Frequency" in the
	// reference manual).
	// We do this gradually to allow PLL and system to stabilize.
	esp.SYSTEM.SetCPU_PER_CONF_PLL_FREQ_SEL(1)

	// Raise the core voltages before the CPU clock goes above 80MHz.
	raiseRegulators()

	// First switch to 160MHz (intermediate step)
	esp.SYSTEM.SetCPU_PER_CONF_CPUPERIOD_SEL(1)
	// Small delay to let PLL stabilize at 160MHz
	for i := 0; i < 1000; i++ {
		_ = esp.SYSTEM.CPU_PER_CONF.Get()
	}

	// Now switch to 240MHz
	esp.SYSTEM.SetCPU_PER_CONF_CPUPERIOD_SEL(2)
	// Small delay to let PLL stabilize at 240MHz
	for i := 0; i < 1000; i++ {
		_ = esp.SYSTEM.CPU_PER_CONF.Get()
	}

	// Clear bss. Repeat many times while we wait for cpu/clock to stabilize
	for x := 0; x < 30; x++ {
		clearbss()
	}

	// Initialize PSRAM if the machine.psram build tag is set.
	startPSRAM()

	// Initialize main system timer used for time.Now.
	initTimer()

	// Set up the Xtensa interrupt vector table.
	interruptInit()

	// Initialize timer alarm interrupt for the scheduler.
	initTimerInterrupt()

	// Initialize the heap, call main.main, etc.
	run()

	// Fallback: if main ever returns, hang the CPU.
	exit(0)
}

// The regulator voltage registers on the internal analog I2C bus, each setting in bits 4-0
// (ESP-IDF regi2c_dig_reg.h, I2C_DIG_REG_EXT_RTC_DREG and I2C_DIG_REG_EXT_DIG_DREG).
const (
	regulatorBlock = 0x6D
	regulatorHost  = 1
	regulatorRTC   = 4
	regulatorDig   = 6
)

// raiseRegulators sets the digital and RTC regulator voltages for 240MHz as
// ESP-IDF does (esp_hw_support/port/esp32s3/rtc_init.c, rtc_set_stored_dbias;
// rtc_clk.c, rtc_clk_cpu_freq_to_pll_mhz). The digital setting is the eFuse
// value DIG_DBIAS_HVT plus 3, at most the setting that reaches 1.3V. The RTC
// setting is the lowest that reaches the digital voltage less 2.5mV. A chip
// whose eFuse block version carries no calibration, or whose DIG_DBIAS_HVT is
// 0, gets ESP-IDF's default of 28 for both. It writes the RTC setting first
// and returns at least 40us after the second write.
func raiseRegulators() {
	dig, rtc := int32(28), int32(28)
	hvt := int32(esp.EFUSE.RD_MAC_SPI_SYS_5.Get() >> 11 & 0x1f)
	if regulatorCalibrated() && hvt != 0 {
		dig = min(regulatorSetting(digVoltage, 13000), hvt+3)
		rtc = regulatorSetting(rtcVoltage, digVoltage(dig)-250)
	}
	romI2CWriteRegMask(regulatorBlock, regulatorHost, regulatorRTC, 4, 0, uint32(rtc))
	romI2CWriteRegMask(regulatorBlock, regulatorHost, regulatorDig, 4, 0, uint32(dig))
	// 9600 cycles last at least 40us at any clock up to 240MHz.
	start := ccount()
	for ccount()-start < 9600 {
	}
}

// regulatorCalibrated reports whether the eFuse block version is one ESP-IDF
// reads the regulator calibration from: v0.1, v1.1, v1.2 and later, or v2.0
// and later. BLK_VERSION_MINOR is in bits 26-24 of RD_MAC_SPI_SYS_3,
// BLK_VERSION_MAJOR in bits 1-0 of RD_SYS_PART1_DATA4 (ESP-IDF efuse_struct.h).
func regulatorCalibrated() bool {
	minor := esp.EFUSE.RD_MAC_SPI_SYS_3.Get() >> 24 & 7
	major := esp.EFUSE.RD_SYS_PART1_DATA4.Get() & 3
	return (major <= 1 && minor == 1) || major > 1 || (major == 1 && minor >= 2)
}

// regulatorSetting answers the lowest setting from 15 to 30 at which voltage
// reaches target, or 31 when none does, as ESP-IDF's search does.
func regulatorSetting(voltage func(setting int32) int32, target int32) int32 {
	setting := int32(15)
	for ; setting < 31; setting++ {
		if voltage(setting) >= target {
			break
		}
	}
	return setting
}

// digVoltage answers the digital regulator voltage at setting in units of
// 0.1mV, from the eFuse fields K_DIG_LDO (RD_MAC_SPI_SYS_4 bits 26-20) and
// V_DIG_DBIAS20 (RD_MAC_SPI_SYS_5 bits 10-3) and ESP-IDF's mid-point values
// K_DIG_MID_MUL10000 211 and V_DIG_MID_MUL10000 10841 (soc/rtc.h).
func digVoltage(setting int32) int32 {
	k := signMagnitude(esp.EFUSE.RD_MAC_SPI_SYS_4.Get()>>20&0x7f, 6)
	v := signMagnitude(esp.EFUSE.RD_MAC_SPI_SYS_5.Get()>>3&0xff, 7)
	return 10841 + v*20 + (211+k)*(setting-20)
}

// rtcVoltage answers the RTC regulator voltage at setting in units of 0.1mV,
// from the eFuse fields K_RTC_LDO (RD_MAC_SPI_SYS_4 bits 19-13) and
// V_RTC_DBIAS20 (bits 4-0 in RD_MAC_SPI_SYS_4 bits 31-27, bits 7-5 in
// RD_MAC_SPI_SYS_5 bits 2-0) and ESP-IDF's mid-point values
// K_RTC_MID_MUL10000 198 and V_RTC_MID_MUL10000 10181 (soc/rtc.h).
func rtcVoltage(setting int32) int32 {
	w4 := esp.EFUSE.RD_MAC_SPI_SYS_4.Get()
	k := signMagnitude(w4>>13&0x7f, 6)
	v := signMagnitude((esp.EFUSE.RD_MAC_SPI_SYS_5.Get()&7)<<5|w4>>27, 7)
	return 10181 + v*20 + (198+k)*(setting-20)
}

// signMagnitude answers the eFuse field x whose bit sign is the sign and
// whose lower bits are the magnitude.
func signMagnitude(x uint32, sign uint32) int32 {
	magnitude := int32(x & (1<<sign - 1))
	if x&(1<<sign) != 0 {
		return -magnitude
	}
	return magnitude
}

// ccount answers the CPU cycle counter.
func ccount() uint32 {
	return uint32(device.AsmFull("rsr {}, CCOUNT", nil))
}

// romI2CWriteRegMask is rom_i2c_writeReg_Mask of the boot ROM (targets/esp32s3.ld).
// It writes data to bits msb to lsb of register reg of block on host's
// internal analog I2C bus.
//
//export rom_i2c_writeReg_Mask
func romI2CWriteRegMask(block, host, reg, msb, lsb, data uint32)

func init() {
	// Initialize UART.
	initStdio()
	checkPSRAM()
}

// interruptInit installs the Xtensa vector table by writing its address
// to the VECBASE special register and ensures all CPU interrupts are
// initially disabled.
func interruptInit() {
	// Disable all CPU interrupts while we configure.
	xtensa.WriteINTENABLE(0)

	// Write the vector table address to VECBASE (SR 231).
	xtensa.WriteVECBASE(uintptr(unsafe.Pointer(&_vector_table)))

	// Clear PS.EXCM and PS.INTLEVEL so that level-1 interrupts can fire.
	// The ROM bootloader leaves PS.EXCM=1 (exception mode), which masks
	// all interrupts at level ≤ EXCMLEVEL (level 1 on ESP32-S3).
	// PS.INTLEVEL may also be non-zero. Both must be 0 for peripheral
	// interrupts to trigger.
	//
	// We also set PS.UM=1 (bit 5) so that level-1 interrupts route to
	// the User exception vector at VECBASE+0x340, where our handler lives.
	// With PS.UM=0 (the ROM default), they would go to the Kernel exception
	// vector at VECBASE+0x300 which is an infinite-loop stub.
	ps := xtensa.ReadPS()
	ps &^= 0x1F // clear INTLEVEL (bits 0-3) and EXCM (bit 4)
	ps |= 0x20  // set PS.UM (bit 5) — use User exception vector
	xtensa.EnableInterrupts(ps)
}

//go:extern _vector_table
var _vector_table [0]uintptr

//go:extern _sbss
var _sbss [0]byte

//go:extern _ebss
var _ebss [0]byte

// CPU interrupt number used for the TIMG0 timer alarm.
const timerAlarmCPUInterrupt = 9

var interruptPending [numCPU]volatile.Register8

func signalInterrupt() {
	interruptPending[currentCPU()].Set(1)
}

var timerAlarmInterrupt interrupt.Interrupt

// timerAlarmHandler clears the timer interrupt at the peripheral level
// and disables INT_ENA to prevent level-triggered re-assertion.
func timerAlarmHandler(interrupt.Interrupt) {
	esp.TIMG0.INT_ENA_TIMERS.ClearBits(1)
	esp.TIMG0.INT_CLR_TIMERS.Set(1)
}

// initTimerInterrupt routes the TIMG0 timer 0 alarm interrupt to a CPU
// interrupt and registers a handler that clears the alarm flag.
func initTimerInterrupt() {
	// Clear any stale timer interrupt before enabling.
	esp.TIMG0.INT_CLR_TIMERS.Set(1)

	// Map the TIMG0 T0 peripheral interrupt to a CPU interrupt line.
	esp.INTERRUPT_CORE0.SetTG_T0_INT_MAP(timerAlarmCPUInterrupt)

	// Register the interrupt handler and enable it once.
	timerAlarmInterrupt = interrupt.New(timerAlarmCPUInterrupt, timerAlarmHandler)
	timerAlarmInterrupt.Enable()
}

// waitForInterrupt halts the CPU until an interrupt arrives, unless one has
// already been handled since interruptPending was cleared. With interrupts
// masked, an interrupt that arrives after the check stays pending, and waiti
// takes it at once: waiti lowers PS.INTLEVEL and halts in one step (Xtensa
// ISA Reference Manual, WAITI).
func waitForInterrupt(core uint32) {
	state := interrupt.Disable()
	if interruptPending[core].Get() == 0 {
		device.Asm("waiti 0")
	}
	interrupt.Restore(state)
}

// sleepTicks waits until the given number of ticks have elapsed. The TIMG0
// alarm interrupt ends the wait. Without the cores scheduler the CPU halts
// until an interrupt; with it, the CPU polls the clock.
func sleepTicks(d timeUnit) {
	printlock()
	machine.FlushSerial()
	printunlock()
	core := currentCPU()
	target := ticks() + d
	for ticks() < target {
		// Set the alarm to fire at the target tick count.
		interruptPending[core].Set(0)

		esp.TIMG0.T0ALARMLO.Set(uint32(target))
		esp.TIMG0.T0ALARMHI.Set(uint32(target >> 32))

		// Enable the alarm (auto-clears when alarm fires).
		esp.TIMG0.T0CONFIG.SetBits(esp.TIMG_TCONFIG_ALARM_EN)

		// Re-enable the timer interrupt (handler disables INT_ENA).
		esp.TIMG0.INT_CLR_TIMERS.Set(1)
		esp.TIMG0.INT_ENA_TIMERS.SetBits(1)

		// Wait for any interrupt (timer alarm or other) or timeout.
		for interruptPending[core].Get() == 0 {
			if ticks() >= target || sleepWoken(core) {
				return
			}
			// The cores scheduler sets sleepWoken from another core without an interrupt.
			if !hasParallelism {
				waitForInterrupt(core)
			}
		}
	}
}

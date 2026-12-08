idf_component_register(SRCS "Operational.cpp" "Provisioning.cpp"
 INCLUDE_DIRS "." REQUIRES arduino espressif__esp32-camera json esp_wifi esp_psram espcoredump nvs_flash mbedtls)
